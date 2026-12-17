package store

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

func trash(tx *sql.Tx, rel, kind, room, msg, sha string, size int64, ident string, now time.Time) error {
	_, err := tx.Exec(`INSERT INTO file_trash (path, at, kind, room, msg, sha256, size, ident) VALUES (?,?,?,?,?,?,?,?)
		ON CONFLICT (path) DO UPDATE SET at = excluded.at, kind = excluded.kind, room = excluded.room, msg = excluded.msg,
		sha256 = excluded.sha256, size = max(excluded.size, file_trash.size), ident = excluded.ident, unlinked = 0`, rel, ms(now), kind, room, msg, sha, size, ident)
	return err
}

func partSize(tx *sql.Tx, room, msg, sha string) int64 {
	var n int64
	_ = tx.QueryRow(`SELECT size FROM file_parts WHERE room = ? AND msg = ? AND sha256 = ?`, room, msg, sha).Scan(&n)
	return n
}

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
			continue
		}
		done, durable := true, true
		if !live {
			done, durable = s.unlink(t)
		}
		switch {
		case !done:
			charge(t)
			continue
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

func (s *Store) unlink(t trashRow) (done, durable bool) {
	parts := strings.Split(t.path, "/")
	if len(parts) < 2 {
		return true, true
	}
	dirs, name := parts[:len(parts)-1], parts[len(parts)-1]
	switch t.kind {
	case "blob", "part", "stage":
		if dirs[0] != "blobs" {
			return true, true
		}
	case "copy":
		if !validRoomID(t.room) || t.path != copyRel(t.room, name) {
			return true, true
		}
	}
	root, err := s.openDir(false, dirs...)
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, ErrBadPath):
		return true, true
	case err != nil:
		return false, false
	}
	defer root.Close()
	dir := s.abs(strings.Join(dirs, "/"))
	var absent bool
	if t.kind == "stage" {

		others, _, gone, err := removeStaging(root, name)
		switch {
		case err != nil:
			return false, false
		case others > 0:
			return true, true
		}
		absent = gone
	} else if keep, gone, err := s.removeQueued(root, t, name); err != nil {
		return false, false
	} else if keep {
		return true, true
	} else {
		absent = gone
	}

	if syncDir(dir) != nil {
		return false, false
	}
	if t.kind == "part" {
		if up, err := s.openDir(false, dirs[:len(dirs)-1]...); err == nil {
			_ = up.Remove(dirs[len(dirs)-1])
			up.Close()
		}
	}

	if absent && t.unlinked {
		return true, true
	}
	return true, dirSyncDurable
}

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

func stagingName(n string) bool {
	if isTmpName(n) {
		return true
	}
	i, err := strconv.Atoi(n)
	return err == nil && i >= 0 && i < core.MaxFiles && strconv.Itoa(i) == n
}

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
			if e.IsDir() {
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
	sub.Close()
	if others > 0 {
		return others, otherBytes, false, nil
	}
	if err := parent.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, 0, false, err
	}
	return 0, 0, false, nil
}
