package store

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

type CopyReq struct {
	Room, Msg, SHA384, Agent, Name string
	Size                           int64
}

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

		olds, err := queryAll(tx, `SELECT path, size, ident FROM file_copies WHERE room = ? AND msg = ? AND sha256 = ? AND agent = ?
			AND state = 'done' AND path != ?`, func(rows *sql.Rows) (trashRow, error) {
			var t trashRow
			err := rows.Scan(&t.path, &t.size, &t.ident)
			return t, err
		}, c.Room, c.Msg, c.SHA384, c.Agent, c.Path)
		if err != nil {
			return err
		}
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
		if sameCopy(root, path.Base(p), ident, q.Size, q.SHA384) {
			return p, true, nil
		}
	}
	return "", false, rows.Err()
}

func sameCopy(root *os.Root, name, ident string, size int64, sha string) bool {
	f, err := root.OpenFile(name, os.O_RDONLY|oNoFollow|oNonBlock, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() || st.Size() != size {
		return false
	}
	if got, err := fileIdent(f); err != nil || got != ident {
		return false
	}
	h := sha512.New384()
	n, err := io.Copy(h, io.LimitReader(f, size+1))
	return err == nil && n == size && hex.EncodeToString(h.Sum(nil)) == sha
}
