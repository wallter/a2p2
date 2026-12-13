package store

// Parts: the bytes of a download in progress, reserved, opened and read
// before they are live.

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

// ReservePart reserves size bytes for a download of sha for msg and
// returns the part: the one in progress, or a new one at 0. ErrNoSpace if
// a new one does not fit [F7].
func (s *Store) ReservePart(ctx context.Context, room, msg, sha string, size int64, now time.Time) (FilePart, error) {
	if !checkIDs(room, msg, sha) || size < 1 {
		return FilePart{}, ErrBadPath
	}
	p := FilePart{Room: room, Msg: msg, SHA384: sha, Size: size}
	// Under fileMu: the queue's unlink of this part's path cannot run
	// between its liveness check and the removal (finding 5).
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
		// a want's reservation passes to the part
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

// OpenPart opens the part file of p for writing at offset have, cutting
// whatever is past it (bytes written after the last row are not counted).
func (s *Store) OpenPart(p FilePart, have int64) (*os.File, error) {
	if !checkIDs(p.Room, p.Msg, p.SHA384) || have < 0 || have > p.Size {
		return nil, ErrBadPath
	}
	path := s.abs(partRel(p.Room, p.Msg, p.SHA384))
	if err := s.mkdirSynced(filepath.Dir(path)); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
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

// PartHave records that have bytes of p are on disk and synced. ErrNotFound
// if the part was dropped meanwhile.
func (s *Store) PartHave(ctx context.Context, p FilePart, have int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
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

// PartBytes reads a whole part (used for a manifest, at most 16 KiB).
func (s *Store) PartBytes(p FilePart, max int64) ([]byte, error) {
	if !checkIDs(p.Room, p.Msg, p.SHA384) {
		return nil, ErrBadPath
	}
	f, err := os.Open(s.abs(partRel(p.Room, p.Msg, p.SHA384)))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, max+1))
}

// PartSHA384 hashes the first have bytes of a part.
func (s *Store) PartSHA384(p FilePart) (string, error) {
	if !checkIDs(p.Room, p.Msg, p.SHA384) {
		return "", ErrBadPath
	}
	f, err := os.Open(s.abs(partRel(p.Room, p.Msg, p.SHA384)))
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

// DropPart removes a download (bytes that did not match, or a refusal
// that ends it), and deletes its file.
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

// ---- parts ----

// CommitPart makes a complete, verified part live for msg [F10]. Under
// fileMu, one transaction asks the gate (the caller's rule: may this
// machine keep the file, is the uploader still the author with an open
// want), checks that the part's row is still there and complete (its
// budget still reserved), and only then moves the bytes to the room's blob
// (or drops them if the blob is held already), syncs the directory, and
// records the bytes as held for msg (how), drops the part row and the
// want, and, for a manifest (items not nil), records its list for msg's
// versions. If the gate says no, or anything fails, the part goes, and
// bytes moved for it unless a live row names them: ErrNotFound for a
// refusal [B3].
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
		// valid: now the bytes move, then the rows that make them live. A
		// file already at the blob's path is the blob only if it hashes to
		// it; anything else there is replaced by the verified part [K2].
		if blobVerified(blob, p.SHA384, p.Size) {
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
				return trash(tx, blobRel(p.Room, p.SHA384), "blob", p.Room, "", p.SHA384, p.Size, "", now) // counted until removed
			}
			return nil
		})
	}
	s.runTrashLocked(ctx, false)
	return err
}
