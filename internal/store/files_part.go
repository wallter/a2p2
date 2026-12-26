package store

import (
	"context"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

func (s *Store) ReservePart(ctx context.Context, room, msg, sha string, size int64, now time.Time) (FilePart, error) {
	if !checkIDs(room, msg, sha) || size < 1 {
		return FilePart{}, ErrBadPath
	}
	p := FilePart{Room: room, Msg: msg, SHA384: sha, Size: size}

	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	err := s.tx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRow(`SELECT size, have FROM file_parts WHERE room = ? AND msg = ? AND sha256 = ?`, room, msg, sha).Scan(&p.Size, &p.Have)
		if err == nil {
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		var reserved int64
		if err := tx.QueryRow(`SELECT coalesce(sum(size), 0) FROM file_wants WHERE room = ? AND msg = ? AND sha256 = ? AND lapsed_at = 0`,
			room, msg, sha).Scan(&reserved); err != nil {
			return err
		}
		why, err := s.fits(tx, room, size-min(reserved, size))
		if err != nil {
			return err
		}
		if why != nil {
			return why
		}
		if _, err := tx.Exec(`DELETE FROM file_trash WHERE path = ?`, partRel(room, msg, sha)); err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO file_parts (room, msg, sha256, size, have, at) VALUES (?,?,?,?,0,?)`, room, msg, sha, size, ms(now))
		return err
	})
	return p, err
}

func (s *Store) OpenPart(p FilePart, have int64) (*os.File, error) {
	if !checkIDs(p.Room, p.Msg, p.SHA384) || have < 0 || have > p.Size {
		return nil, ErrBadPath
	}
	f, err := s.openStoreLeaf(true, os.O_RDWR|os.O_CREATE, 0o600, "blobs", p.Room, "part", p.Msg, p.SHA384)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err == nil && st.Size() < have {
		err = fmt.Errorf("files: the part is shorter than its row")
	}
	if err == nil {
		err = f.Truncate(have)
	}
	if err == nil {
		_, err = f.Seek(have, io.SeekStart)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func (s *Store) PartHave(ctx context.Context, p FilePart, have int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		changesOnly(tx, p.Room)
		res, err := tx.Exec(`UPDATE file_parts SET have = ? WHERE room = ? AND msg = ? AND sha256 = ? AND size >= ?`,
			have, p.Room, p.Msg, p.SHA384, have)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrNotFound
		}
		return nil
	})
}

func (s *Store) PartBytes(p FilePart, max int64) ([]byte, error) {
	if !checkIDs(p.Room, p.Msg, p.SHA384) {
		return nil, ErrBadPath
	}
	f, err := s.openStoreLeaf(false, os.O_RDONLY, 0, "blobs", p.Room, "part", p.Msg, p.SHA384)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, max+1))
}

func (s *Store) PartSHA384(p FilePart) (string, error) {
	if !checkIDs(p.Room, p.Msg, p.SHA384) {
		return "", ErrBadPath
	}
	f, err := s.openStoreLeaf(false, os.O_RDONLY, 0, "blobs", p.Room, "part", p.Msg, p.SHA384)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha512.New384()
	if _, err := io.Copy(h, io.LimitReader(f, p.Size)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (s *Store) DropPart(ctx context.Context, room, msg, sha string, now time.Time) error {
	err := s.tx(ctx, func(tx *sql.Tx) error {
		size := partSize(tx, room, msg, sha)
		res, err := tx.Exec(`DELETE FROM file_parts WHERE room = ? AND msg = ? AND sha256 = ?`, room, msg, sha)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			return trash(tx, partRel(room, msg, sha), "part", room, msg, sha, size, "", now)
		}
		return nil
	})
	if err == nil {
		s.RunTrash(ctx)
	}
	return err
}

func (s *Store) CommitPart(ctx context.Context, p FilePart, how string, items *core.Manifest, now time.Time, gate func() Gate) error {
	if !checkIDs(p.Room, p.Msg, p.SHA384) {
		return ErrBadPath
	}
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	blob := s.blobPath(p.Room, p.SHA384)
	if err := s.mkdirSynced(filepath.Dir(blob)); err != nil {
		return fileErr("write", err)
	}
	part := s.abs(partRel(p.Room, p.Msg, p.SHA384))
	moved := false
	err := s.gated(ctx, gate, func(tx *sql.Tx) error {
		var size, have int64
		if err := tx.QueryRow(`SELECT size, have FROM file_parts WHERE room = ? AND msg = ? AND sha256 = ?`,
			p.Room, p.Msg, p.SHA384).Scan(&size, &have); err != nil || size != p.Size || have != p.Size {
			return ErrNotFound
		}

		if s.blobVerified(p.Room, p.SHA384, p.Size) {
			if err := os.Remove(part); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fileErr("write", err)
			}
		} else if err := os.Rename(part, blob); err != nil {
			return fileErr("write", err)
		} else {
			moved = true
		}
		if err := syncDir(filepath.Dir(blob)); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM file_parts WHERE room = ? AND msg = ? AND sha256 = ?`, p.Room, p.Msg, p.SHA384); err != nil {
			return err
		}
		if err := holdTx(tx, p.Room, p.SHA384, p.Msg, how, p.Size); err != nil {
			return err
		}
		if items != nil {
			return listTx(tx, p.Room, p.Msg, p.SHA384, *items)
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrRefused) || errors.Is(err, ErrStale) {
			err = ErrNotFound
		}
		_ = s.tx(context.WithoutCancel(ctx), func(tx *sql.Tx) error {
			size := partSize(tx, p.Room, p.Msg, p.SHA384)
			if _, err := tx.Exec(`DELETE FROM file_parts WHERE room = ? AND msg = ? AND sha256 = ?`, p.Room, p.Msg, p.SHA384); err != nil {
				return err
			}
			if err := trash(tx, partRel(p.Room, p.Msg, p.SHA384), "part", p.Room, p.Msg, p.SHA384, size, "", now); err != nil {
				return err
			}
			if moved {
				return trash(tx, blobRel(p.Room, p.SHA384), "blob", p.Room, "", p.SHA384, p.Size, "", now)
			}
			return nil
		})
	}
	s.runTrashLocked(ctx, false)
	return err
}
