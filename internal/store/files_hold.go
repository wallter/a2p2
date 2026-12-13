package store

// Holding bytes: the rows that make verified bytes held for a message,
// and opening them for reading.

import (
	"context"
	"database/sql"
	"io"
	"os"

	"github.com/wallter/a2p2/internal/core"
)

// holdTx records bytes sha (on disk at its blob path) as held for msg.
func holdTx(tx *sql.Tx, room, sha, msg, how string, size int64) error {
	if _, err := tx.Exec(`INSERT INTO files (room, sha256, size, state) VALUES (?,?,?,'held') ON CONFLICT DO NOTHING`,
		room, sha, size); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO file_for (room, sha256, msg, how) VALUES (?,?,?,?)
		ON CONFLICT (room, sha256, msg) DO UPDATE SET how = excluded.how WHERE file_for.how = 'local'`, room, sha, msg, how); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM file_trash WHERE path = ?`, blobRel(room, sha)); err != nil {
		return err
	}
	_, err := tx.Exec(`DELETE FROM file_wants WHERE room = ? AND msg = ? AND sha256 = ?`, room, msg, sha)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`DELETE FROM file_lists WHERE room = ?1 AND state != ?2 AND record IN (`+versionsSQL+`)`,
		room, ListInvalid, room, sha, msg)
	return err
}

// UseHeld records bytes already held in room for another message as
// usable for msg (how local, never served for it).
func (s *Store) UseHeld(ctx context.Context, room, sha, msg string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow(`SELECT count(*) FROM files WHERE room = ? AND sha256 = ?`, room, sha).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		_, err := tx.Exec(`INSERT INTO file_for (room, sha256, msg, how) VALUES (?,?,?,?) ON CONFLICT DO NOTHING`,
			room, sha, msg, HowLocal)
		return err
	})
}

// OpenBlob opens verified bytes sha of room for reading.
func (s *Store) OpenBlob(room, sha string) (*os.File, error) {
	if !validRoomID(room) || !core.ValidSHA384(sha) {
		return nil, ErrBadPath
	}
	f, err := os.Open(s.blobPath(room, sha))
	if err != nil || !s.unverifiedHas(room, sha) {
		return f, err
	}
	// The last start could not examine it: hashed through the handle that
	// is served, before a byte is served, and only then trusted [W1].
	ok, err := handleHash(f, sha, -1)
	if err == nil && ok {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil || !ok {
		f.Close()
		return nil, errUnverifiedBlob
	}
	s.unverifiedClear(room, sha)
	return f, nil
}
