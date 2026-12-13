package store

// The room's setting for files, and whether the person is asked before
// agents here send.

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// FileMode returns the room's setting (carry unless set).
func (rd *Reader) FileMode(room string) (string, error) {
	var m string
	err := rd.tx.QueryRow(`SELECT mode FROM room_files WHERE room = ?`, room).Scan(&m)
	if errors.Is(err, sql.ErrNoRows) {
		return FilesCarry, nil
	}
	return m, err
}

// ---- small writes ----

// SetFileMode sets the room's setting for files.
func (s *Store) SetFileMode(ctx context.Context, room, mode string, now time.Time) error {
	if mode != FilesOff && mode != FilesCarry && mode != FilesKeep {
		return errors.New("files: the setting is off, carry or keep")
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := checkGen(tx, room, 0); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO room_files (room, mode, decided_at) VALUES (?,?,?)
			ON CONFLICT (room) DO UPDATE SET mode = excluded.mode, decided_at = excluded.decided_at`, room, mode, ms(now))
		return err
	})
}

// SetFilesAsk sets whether the person is asked before agents here send
// files into room (D102).
func (s *Store) SetFilesAsk(ctx context.Context, room string, ask bool, now time.Time) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := checkGen(tx, room, 0); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO room_files (room, mode, ask, decided_at) VALUES (?,?,?,?)
			ON CONFLICT (room) DO UPDATE SET ask = excluded.ask, decided_at = excluded.decided_at`, room, FilesCarry, ask, ms(now))
		return err
	})
}

// FilesAsk reports whether the person is asked before agents here send
// files into room.
func (rd *Reader) FilesAsk(room string) (ask bool, err error) {
	err = rd.tx.QueryRow(`SELECT ask FROM room_files WHERE room = ?`, room).Scan(&ask)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return ask, err
}
