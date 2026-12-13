package store

// Copies for agents: a room's verified bytes written for one agent, and
// the identity that keeps the copy from being another file's.

import (
	"context"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"time"
)

// CopyReq names a copy of sha for msg to write for agent, named after
// name (sanitised) under files/<room>/.
type CopyReq struct {
	Room, Msg, SHA384, Agent, Name string
	Size                           int64
}

// PublishCopy writes a copy of the room's verified bytes for an agent and
// publishes it, under fileMu, which every deletion also takes. A done copy
// of the same file for the same agent, still on disk unchanged (the size
// and the file identity it was published with), is handed out again: a
// re-fetch does not write "name (2)". A copy that is written anew sends the
// agent's earlier copies of the file to the deletion queue when it is
// published.
//
//  1. One transaction asks the gate (the permission and the version
//     shown), then hands out an unchanged earlier copy if there is one,
//     or checks the budget, chooses a free name and records the copy as
//     being written with its temporary name.
//  2. The bytes are copied from the blob to the temporary name in
//     files/<room> (opened one component at a time, never through a link),
//     asking live before every read, synced and checked against the hash.
//  3. One transaction asks the gate again, links the final name to the
//     temporary file (a hard link fails on an existing name, so it never
//     replaces a file, on every system), records the identity of the file
//     it linked, syncs the directory and marks the copy written.
//
// If the gate says no: ErrCopyRefused, and nothing of the copy is left.
func (s *Store) PublishCopy(ctx context.Context, q CopyReq, gate func() Gate, live func() bool) (FileCopy, error) {
	if !checkIDs(q.Room, q.Msg, q.SHA384) || q.Size < 1 {
		return FileCopy{}, ErrBadPath
	}
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	root, err := s.openDir(true, "files", q.Room)
	if err != nil {
		return FileCopy{}, err
	}
	defer root.Close()
	dir := s.abs(copyDirRel(q.Room))
	tmp := tmpName()
	c := FileCopy{Room: q.Room, Msg: q.Msg, SHA384: q.SHA384, Agent: q.Agent, State: "writing", Size: q.Size}
	reserved := false
	reuse := false
	err = s.gated(ctx, gate, func(tx *sql.Tx) error {
		if p, ok, err := reusableCopy(tx, root, q); err != nil {
			return err
		} else if ok {
			c.Path, c.State = p, "done"
			reuse = true
			return nil
		}
		why, err := s.fits(tx, q.Room, q.Size)
		if err != nil {
			return err
		}
		if why != nil {
			return why
		}
		base := SafeName(q.Name)
		for i := 1; i < 1000; i++ {
			cand := base
			if i > 1 {
				cand = numbered(base, i)
			}
			rel := copyRel(q.Room, cand)
			var n int
			if err := tx.QueryRow(`SELECT count(*) FROM file_copies WHERE room = ? AND path = ?`, q.Room, rel).Scan(&n); err != nil {
				return err
			}
			if _, err := root.Lstat(cand); n > 0 || !errors.Is(err, fs.ErrNotExist) {
				continue
			}
			c.Path = rel
			_, err := tx.Exec(`INSERT INTO file_copies (room, msg, sha256, agent, path, state, size, tmp) VALUES (?,?,?,?,?,?,?,?)`,
				q.Room, q.Msg, q.SHA384, q.Agent, rel, c.State, q.Size, tmp)
			reserved = err == nil
			return err
		}
		return errors.New("files: no free name for the copy")
	})
	if err != nil {
		return FileCopy{}, err
	}
	name := path.Base(c.Path)
	linked, done := false, false
	defer func() {
		if !done {
			if linked {
				// not committed: the final name is the file just linked
				if ts, terr := root.Lstat(tmp); terr == nil {
					if fsI, ferr := root.Lstat(name); ferr == nil && os.SameFile(ts, fsI) {
						_ = root.Remove(name)
					}
				}
			}
			if reserved {
				_ = s.tx(context.WithoutCancel(ctx), func(tx *sql.Tx) error {
					_, err := tx.Exec(`DELETE FROM file_copies WHERE room = ? AND path = ? AND state = 'writing'`, c.Room, c.Path)
					return err
				})
			}
		}
		_ = root.Remove(tmp)
		_ = syncDir(dir)
		s.runTrashLocked(context.WithoutCancel(ctx), false)
	}()
	if reuse {
		// The earlier copy stands: nothing was written and nothing is
		// left to clean up (no name reserved, no temporary file made).
		done = true
		return c, nil
	}
	if err := s.writeCopy(root, tmp, q, live); err != nil {
		return FileCopy{}, err
	}
	err = s.gated(ctx, gate, func(tx *sql.Tx) error {
		if err := root.Link(tmp, name); err != nil {
			return err
		}
		linked = true
		ident, err := identOf(root, name)
		if err != nil {
			return err
		}
		if err := syncDir(dir); err != nil {
			return err
		}
		res, err := tx.Exec(`UPDATE file_copies SET state = 'done', tmp = '', ident = ? WHERE room = ? AND path = ? AND state = 'writing' AND tmp = ?`,
			ident, c.Room, c.Path, tmp)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrCopyRefused
		}
		// the agent's earlier copies of this file are not handed out again
		rows, err := tx.Query(`SELECT path, size, ident FROM file_copies WHERE room = ? AND msg = ? AND sha256 = ? AND agent = ?
			AND state = 'done' AND path != ?`, c.Room, c.Msg, c.SHA384, c.Agent, c.Path)
		if err != nil {
			return err
		}
		var olds []trashRow
		for rows.Next() {
			var t trashRow
			if err := rows.Scan(&t.path, &t.size, &t.ident); err != nil {
				rows.Close()
				return err
			}
			olds = append(olds, t)
		}
		rows.Close()
		for _, t := range olds {
			if err := trash(tx, t.path, "copy", c.Room, c.Msg, c.SHA384, t.size, t.ident, time.Now()); err != nil {
				return err
			}
			if _, err := tx.Exec(`DELETE FROM file_copies WHERE room = ? AND path = ?`, c.Room, t.path); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return FileCopy{}, err
	}
	done = true
	c.State = "done"
	return c, nil
}

// writeCopy copies the room's blob to tmp in root, asking live before
// every read of at most 64 KiB, synced and checked against size and hash.
func (s *Store) writeCopy(root *os.Root, tmp string, q CopyReq, live func() bool) error {
	src, err := s.OpenBlob(q.Room, q.SHA384)
	if err != nil {
		return err
	}
	defer src.Close()
	out, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	h := sha512.New384()
	n, err := io.Copy(io.MultiWriter(out, h), &liveReader{r: src, live: live})
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && (n != q.Size || hex.EncodeToString(h.Sum(nil)) != q.SHA384) {
		err = ErrBadBytes
	}
	return err
}

type liveReader struct {
	r    io.Reader
	live func() bool
}

func (l *liveReader) Read(p []byte) (int, error) {
	if l.live != nil && !l.live() {
		return 0, ErrCopyRefused
	}
	if len(p) > 64<<10 {
		p = p[:64<<10]
	}
	return l.r.Read(p)
}

// identOf is the identity of the regular file name in root, opened without
// following a link.
func identOf(root *os.Root, name string) (string, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|oNoFollow, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", ErrBadPath
	}
	return fileIdent(f)
}

// reusableCopy is the path of a done copy of the same file for the same
// agent, of the size q asks: still on disk under its final name, and its
// identity the one recorded when it was published, so whatever the agent
// did to it (replaced, rewritten, moved) is not handed out again.
func reusableCopy(tx *sql.Tx, root *os.Root, q CopyReq) (string, bool, error) {
	rows, err := tx.Query(`SELECT path, ident FROM file_copies WHERE room = ? AND msg = ? AND sha256 = ? AND agent = ? AND state = 'done' AND size = ?`,
		q.Room, q.Msg, q.SHA384, q.Agent, q.Size)
	if err != nil {
		return "", false, err
	}
	defer rows.Close()
	for rows.Next() {
		var p, ident string
		if err := rows.Scan(&p, &ident); err != nil {
			return "", false, err
		}
		// Looked at, never opened, until known a regular file: a FIFO in
		// place of the copy must not block the open (PROTOCOL 10.8).
		if st, err := root.Lstat(path.Base(p)); err != nil || !st.Mode().IsRegular() {
			continue
		}
		if got, err := identOf(root, path.Base(p)); err != nil || got != ident {
			continue
		}
		// The identity holds a modification time a program can set back:
		// the bytes are read again, so what is handed out is the file.
		if sameBytes(root, path.Base(p), q.Size, q.SHA384) {
			return p, true, nil
		}
	}
	return "", false, rows.Err()
}

// sameBytes reports whether name under root is a regular file of size
// bytes whose SHA-384 is sha (hex), opened without following a link.
func sameBytes(root *os.Root, name string, size int64, sha string) bool {
	f, err := root.OpenFile(name, os.O_RDONLY|oNoFollow, 0) // Lstat above: a regular file
	if err != nil {
		return false
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() || st.Size() != size {
		return false
	}
	h := sha512.New384()
	n, err := io.Copy(h, f)
	return err == nil && n == size && hex.EncodeToString(h.Sum(nil)) == sha
}
