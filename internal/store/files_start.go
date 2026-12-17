package store

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

func (s *Store) ReconcileFiles(ctx context.Context) error {
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	if err := s.tx(ctx, func(tx *sql.Tx) error {
		ps, err := queryAll(tx, `SELECT room, msg, sha256 FROM file_parts`, func(rows *sql.Rows) (FilePart, error) {
			var p FilePart
			err := rows.Scan(&p.Room, &p.Msg, &p.SHA384)
			return p, err
		})
		if err != nil {
			return err
		}
		for _, p := range ps {
			size := partSize(tx, p.Room, p.Msg, p.SHA384)
			if _, err := tx.Exec(`DELETE FROM file_parts WHERE room = ? AND msg = ? AND sha256 = ?`, p.Room, p.Msg, p.SHA384); err != nil {
				return err
			}
			if err := trash(tx, partRel(p.Room, p.Msg, p.SHA384), "part", p.Room, p.Msg, p.SHA384, size, "", time.Now()); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	s.runTrashLocked(ctx, true)
	if err := s.reconcileCopies(ctx); err != nil {
		return err
	}
	if err := s.reconcileBlobs(ctx); err != nil {
		return err
	}
	base := s.abs("blobs")
	_ = filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !isTmpName(d.Name()) {
			return nil
		}
		_ = os.Remove(p)
		return nil
	})
	return s.removeUnnamed(ctx)
}

func (s *Store) reconcileCopies(ctx context.Context) error {
	type row struct {
		FileCopy
		tmp, ident string
	}
	var all []row
	if err := s.View(ctx, func(rd *Reader) error {
		rows, err := rd.tx.Query(`SELECT room, msg, sha256, agent, path, state, size, tmp, ident FROM file_copies`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c row
			if err := rows.Scan(&c.Room, &c.Msg, &c.SHA384, &c.Agent, &c.Path, &c.State, &c.Size, &c.tmp, &c.ident); err != nil {
				return err
			}
			all = append(all, c)
		}
		return rows.Err()
	}); err != nil {
		return err
	}
	for _, c := range all {
		root, err := s.openDir(false, "files", c.Room)
		if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, ErrBadPath) {
			continue
		}
		name := path.Base(c.Path)
		drop := root == nil
		if root != nil {
			switch c.State {
			case "writing":
				drop = true
				if c.tmp != "" && strings.HasPrefix(c.tmp, tmpPrefix) && !strings.ContainsAny(c.tmp, `/\`) {
					ts, terr := root.Lstat(c.tmp)
					fsI, ferr := root.Lstat(name)
					if terr == nil && ferr == nil && os.SameFile(ts, fsI) {
						_ = root.Remove(name)
					}
					_ = root.Remove(c.tmp)
					_ = syncDir(s.abs(copyDirRel(c.Room)))
				}
			default:
				id, err := identOf(root, name)
				switch {
				case errors.Is(err, fs.ErrNotExist), errors.Is(err, ErrBadPath), errors.Is(err, ErrNotRegular):
					drop = true
				case err == nil && id != c.ident:
					drop = true
				}
			}
			root.Close()
		}
		if drop {
			if err := s.tx(ctx, func(tx *sql.Tx) error {
				_, err := tx.Exec(`DELETE FROM file_copies WHERE room = ? AND path = ?`, c.Room, c.Path)
				return err
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) reconcileBlobs(ctx context.Context) error {
	type key struct{ room, sha string }
	var ks []key
	if err := s.View(ctx, func(rd *Reader) error {
		rows, err := rd.tx.Query(`SELECT room, sha256 FROM files`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var k key
			if err := rows.Scan(&k.room, &k.sha); err != nil {
				return err
			}
			ks = append(ks, k)
		}
		return rows.Err()
	}); err != nil {
		return err
	}
	s.unverifiedReset()
	for _, k := range ks {
		if !validRoomID(k.room) || !core.ValidSHA384(k.sha) {
			continue
		}
		root, err := s.openDir(false, "blobs", k.room)
		gone := errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrBadPath)

		unknown := err != nil && !gone
		if err == nil {
			st, lerr := root.Lstat(k.sha)
			switch {
			case errors.Is(lerr, fs.ErrNotExist):
				gone = true
			case lerr != nil:
				unknown = true
			case !st.Mode().IsRegular():
				gone = true
			default:
				switch ok, herr := rootHash(root, k.sha, k.sha); {
				case herr != nil:
					unknown = true
				case !ok:

					_ = root.Remove(k.sha)
					gone = true
				}
			}
			root.Close()
		}
		if unknown {
			s.unverifiedMark(k.room, k.sha)
			continue
		}
		if !gone {
			continue
		}
		if err := s.tx(ctx, func(tx *sql.Tx) error {
			for _, q := range []string{`DELETE FROM files WHERE room = ? AND sha256 = ?`, `DELETE FROM file_for WHERE room = ? AND sha256 = ?`} {
				if _, err := tx.Exec(q, k.room, k.sha); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) removeUnnamed(ctx context.Context) error {
	base := s.abs("blobs")
	var unknown, unknownBytes int64
	defer func() { s.unknownFiles.Store(unknown); s.unknownBytes.Store(unknownBytes) }()
	return filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, rerr := filepath.Rel(s.root, p)
		if rerr != nil {
			return nil
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if d.IsDir() {
			if len(parts) == 3 && parts[1] == ".staging" && validReqID(parts[2]) {
				live := true
				_ = s.View(ctx, func(rd *Reader) (e error) {
					live, e = livePath(rd.tx, trashRow{kind: "stage", msg: parts[2]})
					return e
				})
				if !live {

					if root, err := s.openDir(false, "blobs", ".staging"); err == nil {
						others, otherBytes, _, err := removeStaging(root, parts[2])
						root.Close()
						if err == nil && others > 0 {
							unknown += others + 1
							unknownBytes += otherBytes
						}
					}
					return filepath.SkipDir
				}
			}
			return nil
		}
		var t trashRow
		switch {
		case len(parts) == 3 && validRoomID(parts[1]) && core.ValidSHA384(parts[2]):
			t = trashRow{kind: "blob", room: parts[1], sha: parts[2]}
		case len(parts) == 4 && parts[1] == ".staging" && validReqID(parts[2]):
			return nil
		case len(parts) == 5 && validRoomID(parts[1]) && parts[2] == "part" && validMsgID(parts[3]) && core.ValidSHA384(parts[4]):
			if d.Type().IsRegular() {

				return s.removeOrQueue(ctx, p, trashRow{kind: "part", room: parts[1], msg: parts[3], sha: parts[4]}, d)
			}
			return nil
		default:
			unknown++
			if fi, err := d.Info(); err == nil {
				unknownBytes += fi.Size()
			}
			return nil
		}
		live := true
		_ = s.View(ctx, func(rd *Reader) (e error) {
			live, e = livePath(rd.tx, t)
			return e
		})
		if !live {
			return s.removeOrQueue(ctx, p, t, d)
		}
		return nil
	})
}

func (s *Store) removeOrQueue(ctx context.Context, p string, t trashRow, d fs.DirEntry) error {
	err := os.Remove(p)
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	var size int64
	if fi, ierr := d.Info(); ierr == nil {
		size = fi.Size()
	}
	rel, rerr := filepath.Rel(s.root, p)
	if rerr != nil {
		return nil
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		if t.kind == "part" {

			var want int64
			_ = tx.QueryRow(`SELECT size FROM file_wants WHERE room = ? AND msg = ? AND sha256 = ? AND lapsed_at = 0`, t.room, t.msg, t.sha).Scan(&want)
			size = max(size, want)
		}
		return trash(tx, filepath.ToSlash(rel), t.kind, t.room, t.msg, t.sha, size, "", time.Now())
	})
}
