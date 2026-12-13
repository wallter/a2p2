package store

// The deletion queue: only what a2p2 installed is removed, by the
// identity recorded when it was, and never a file that only has the same
// name.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// trash queues path for deletion after the commit; ident, for a copy, is
// the identity of the file published there.
func trash(tx *sql.Tx, rel, kind, room, msg, sha string, size int64, ident string, now time.Time) error {
	_, err := tx.Exec(`INSERT INTO file_trash (path, at, kind, room, msg, sha256, size, ident) VALUES (?,?,?,?,?,?,?,?)
		ON CONFLICT (path) DO UPDATE SET at = excluded.at, kind = excluded.kind, room = excluded.room, msg = excluded.msg,
		sha256 = excluded.sha256, size = max(excluded.size, file_trash.size), ident = excluded.ident, unlinked = 0`, rel, ms(now), kind, room, msg, sha, size, ident)
	return err
}

// partSize is the declared size of a download's part, the bytes it counts
// against the budgets while it is held; 0 when there is no such part. A
// part is queued with it, so it keeps counting while its file stays on disk.
func partSize(tx *sql.Tx, room, msg, sha string) int64 {
	var n int64
	_ = tx.QueryRow(`SELECT size FROM file_parts WHERE room = ? AND msg = ? AND sha256 = ?`, room, msg, sha).Scan(&n)
	return n
}

// stageSize is the room and the bytes a send's staged files hold (the
// files it copied, not those kept in place), as stagedUsage counts them
// while the send is pending; the request's row keeps its draft once decided.
func stageSize(tx *sql.Tx, id string) (room string, size int64) {
	var d string
	if err := tx.QueryRow(`SELECT room, draft FROM requests WHERE id = ?`, id).Scan(&room, &d); err != nil {
		return "", 0
	}
	var df draftFiles
	_ = json.Unmarshal([]byte(d), &df)
	for _, f := range df.Files {
		if !f.Kept {
			size += f.Size
		}
	}
	return room, size
}

// RunTrash deletes what the queue names, skipping any path a live row
// names again; run after every change that queues, on the background
// timer, and at every start.
func (s *Store) RunTrash(ctx context.Context) {
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	s.runTrashLocked(ctx, false)
}

type trashRow struct {
	path, kind, room, msg, sha, ident string
	size                              int64
	unlinked                          bool
}

// runTrashLocked runs the queue. An entry whose removal was not durable
// (unlinked: a directory that cannot be synced) is looked at again only at
// a start.
func (s *Store) runTrashLocked(ctx context.Context, atStart bool) {
	var rows []trashRow
	_ = s.View(ctx, func(rd *Reader) error {
		q, err := rd.tx.Query(`SELECT path, kind, room, msg, sha256, size, ident, unlinked FROM file_trash ORDER BY path`)
		if err != nil {
			return err
		}
		defer q.Close()
		for q.Next() {
			var t trashRow
			if err := q.Scan(&t.path, &t.kind, &t.room, &t.msg, &t.sha, &t.size, &t.ident, &t.unlinked); err != nil {
				return err
			}
			if !t.unlinked || atStart {
				rows = append(rows, t)
			}
		}
		return q.Err()
	})
	// A queued blob is left out of the budgets only while its file is known
	// to be absent (unlinked); whenever a run, a start's included, cannot
	// show it absent or remove it, the mark is cleared, so the row is
	// charged again and retried by every run like any pending removal.
	charge := func(t trashRow) {
		if t.unlinked {
			_ = s.tx(ctx, func(tx *sql.Tx) error {
				_, err := tx.Exec(`UPDATE file_trash SET unlinked = 0 WHERE path = ?`, t.path)
				return err
			})
		}
	}
	for _, t := range rows {
		live := true
		if err := s.View(ctx, func(rd *Reader) (err error) {
			live, err = livePath(rd.tx, t)
			return err
		}); err != nil {
			charge(t)
			continue // fail closed: tried again later
		}
		done, durable := true, true
		if !live {
			done, durable = s.unlink(t)
		}
		switch {
		case !done:
			charge(t)
			continue // kept: tried again at the next run and at every start
		case !durable:
			_ = s.tx(ctx, func(tx *sql.Tx) error {
				_, err := tx.Exec(`UPDATE file_trash SET unlinked = 1 WHERE path = ?`, t.path)
				return err
			})
		default:
			_ = s.tx(ctx, func(tx *sql.Tx) error {
				_, err := tx.Exec(`DELETE FROM file_trash WHERE path = ?`, t.path)
				return err
			})
		}
	}
}

// livePath says whether a live row names t's path again.
func livePath(tx *sql.Tx, t trashRow) (bool, error) {
	var n int
	var err error
	switch t.kind {
	case "blob":
		err = tx.QueryRow(`SELECT count(*) FROM files WHERE room = ? AND sha256 = ?`, t.room, t.sha).Scan(&n)
	case "part":
		err = tx.QueryRow(`SELECT count(*) FROM file_parts WHERE room = ? AND msg = ? AND sha256 = ?`, t.room, t.msg, t.sha).Scan(&n)
	case "copy":
		err = tx.QueryRow(`SELECT count(*) FROM file_copies WHERE room = ? AND path = ?`, t.room, t.path).Scan(&n)
	case "stage":
		err = tx.QueryRow(`SELECT count(*) FROM requests WHERE id = ? AND state = ?`, t.msg, RequestPending).Scan(&n)
	}
	return n > 0, err
}

// unlink removes one queued path through its directory, opened one
// component at a time without following a link. done: the entry may leave
// the queue (the path is gone, or what is there is provably not what a2p2
// put there); durable: the removal is synced. Any lookup or removal error
// is not done [B4].
func (s *Store) unlink(t trashRow) (done, durable bool) {
	parts := strings.Split(t.path, "/")
	if len(parts) < 2 {
		return true, true
	}
	dirs, name := parts[:len(parts)-1], parts[len(parts)-1]
	switch t.kind {
	case "blob", "part", "stage":
		if dirs[0] != "blobs" {
			return true, true // never a path a2p2 queues: nothing to remove
		}
	case "copy":
		if !validRoomID(t.room) || t.path != copyRel(t.room, name) {
			return true, true
		}
	}
	root, err := s.openDir(false, dirs...)
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, ErrBadPath):
		return true, true // no directory of a2p2's there, so nothing of it below
	case err != nil:
		return false, false
	}
	defer root.Close()
	dir := s.abs(strings.Join(dirs, "/"))
	var absent bool
	if t.kind == "stage" {
		// only the files a2p2 generates there; the directory goes only if
		// nothing else is left in it, and what is left a start counts [W2]
		others, _, gone, err := removeStaging(root, name)
		switch {
		case err != nil:
			return false, false
		case others > 0:
			return true, true // what is left is not a2p2's: never removed
		}
		absent = gone
	} else if keep, gone, err := s.removeQueued(root, t, name); err != nil {
		return false, false
	} else if keep {
		return true, true // not a file a2p2 wrote, or not the one published: never removed
	} else {
		absent = gone
	}
	// Removed now, or already absent (perhaps by an earlier run whose
	// directory sync failed): either way the entry leaves the queue only
	// once a sync succeeds [S5].
	if syncDir(dir) != nil {
		return false, false
	}
	if t.kind == "part" {
		if up, err := s.openDir(false, dirs[:len(dirs)-1]...); err == nil {
			_ = up.Remove(dirs[len(dirs)-1]) // the message's part directory, if now empty
			up.Close()
		}
	}
	// A removal done where a directory cannot be synced (unlinked) is
	// finished when a start finds the path gone: a crash that undid it
	// would have put the file back [W6]. Without this the entry was marked
	// unlinked again at every start and never left the queue.
	if absent && t.unlinked {
		return true, true
	}
	return true, dirSyncDurable
}

// removeQueued removes the regular file name in root for t, if it is
// there. keep: what is there is not a file a2p2 wrote (a link, a
// directory, or for a copy another file than the one published), and is
// left; absent: nothing was there; err: a lookup or the removal failed.
func (s *Store) removeQueued(root *os.Root, t trashRow, name string) (keep, absent bool, err error) {
	st, err := root.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, true, nil
	case err != nil:
		return false, false, err
	case !st.Mode().IsRegular():
		return true, false, nil
	}
	if t.kind == "copy" {
		id, err := identOf(root, name)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return false, true, nil
		case err != nil:
			return false, false, err
		case t.ident == "" || id != t.ident:
			return true, false, nil
		}
	}
	if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, false, err
	}
	return false, false, nil
}

// stagingName: exactly a name a2p2 gives a file inside a request's
// staging directory (a file's number, or a temporary file's name as
// tmpName makes it).
func stagingName(n string) bool {
	if isTmpName(n) {
		return true
	}
	i, err := strconv.Atoi(n)
	return err == nil && i >= 0 && i < core.MaxFiles && strconv.Itoa(i) == n
}

// removeStaging removes the staging directory name in parent: each
// regular file in it with a name a2p2 generates, then the directory if
// nothing else is left [W2]. others counts what was left (anything at
// name that is not a directory counts as one); absent: nothing was there.
// otherBytes is the size of what was left.
func removeStaging(parent *os.Root, name string) (others, otherBytes int64, absent bool, err error) {
	st, err := parent.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return 0, 0, true, nil
	case err != nil:
		return 0, 0, false, err
	case !st.IsDir():
		return 1, st.Size(), false, nil
	}
	sub, err := parent.OpenRoot(name)
	if err != nil {
		return 0, 0, false, err
	}
	d, err := sub.Open(".")
	if err != nil {
		sub.Close()
		return 0, 0, false, err
	}
	ents, err := d.ReadDir(-1)
	d.Close()
	if err != nil {
		sub.Close()
		return 0, 0, false, err
	}
	for _, e := range ents {
		if !stagingName(e.Name()) || !e.Type().IsRegular() {
			others++
			if e.IsDir() { // what is inside it is the person's too
				_ = fs.WalkDir(sub.FS(), e.Name(), func(_ string, w fs.DirEntry, werr error) error {
					if werr != nil || !w.Type().IsRegular() {
						return nil
					}
					if fi, ierr := w.Info(); ierr == nil {
						otherBytes += fi.Size()
					}
					return nil
				})
			} else if fi, ierr := e.Info(); ierr == nil {
				otherBytes += fi.Size()
			}
			continue
		}
		if err := sub.Remove(e.Name()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			sub.Close()
			return 0, 0, false, err
		}
	}
	sub.Close() // before the directory's removal: Windows refuses an open one
	if others > 0 {
		return others, otherBytes, false, nil
	}
	if err := parent.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, 0, false, err
	}
	return 0, 0, false, nil
}
