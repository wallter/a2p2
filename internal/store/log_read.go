package store

// Reading the log: LogRooms, LogRoom and Log, and the member cache
// derived from it (ReplaceMembers, RoomMembers).

import (
	"context"
	"database/sql"
	"errors"
)

// LogRooms lists the rooms that have a log (created or joined on the new
// path) and are not left.
func (s *Store) LogRooms(ctx context.Context) ([]LogRoom, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, label, create_id, gen, left_at FROM rooms
		WHERE create_id != '' AND left_at = 0 ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LogRoom
	for rows.Next() {
		var r LogRoom
		var left int64
		if err := rows.Scan(&r.ID, &r.Label, &r.CreateID, &r.Gen, &left); err != nil {
			return nil, err
		}
		r.Left = left != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

// LogRoom returns one room's log facts, left or not, or ErrNotFound.
func (s *Store) LogRoom(ctx context.Context, id string) (LogRoom, error) {
	r := LogRoom{ID: id}
	var left int64
	err := s.db.QueryRowContext(ctx, `SELECT label, create_id, gen, left_at FROM rooms WHERE id = ?`, id).
		Scan(&r.Label, &r.CreateID, &r.Gen, &left)
	if errors.Is(err, sql.ErrNoRows) {
		return LogRoom{}, ErrNotFound
	}
	r.Left = left != 0
	return r, err
}

// Log returns a room's stored log in arrival order: by batch, then by
// position in the batch. The create entry is batch 0. Replaying the
// batches in this order into a fresh membership machine gives the state
// it had.
func (s *Store) Log(ctx context.Context, room string) ([]LogRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, author, seq, bytes, sig, state, reason, batch, batch_pos, arrival
		FROM log WHERE room = ? ORDER BY batch, batch_pos`, room)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LogRow
	for rows.Next() {
		var r LogRow
		if err := rows.Scan(&r.ID, &r.Author, &r.Seq, &r.Header, &r.Sig, &r.State, &r.Reason, &r.Batch, &r.Pos, &r.Arrival); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ReplaceMembers replaces a room's member cache.
func (s *Store) ReplaceMembers(ctx context.Context, room string, members []RoomMember) error {
	return s.tx(ctx, func(tx *sql.Tx) error { return replaceMembers(tx, room, members) })
}

func replaceMembers(tx *sql.Tx, room string, members []RoomMember) error {
	if _, err := tx.Exec(`DELETE FROM room_members WHERE room = ?`, room); err != nil {
		return err
	}
	for _, m := range members {
		if err := putMember(tx, room, m); err != nil {
			return err
		}
	}
	return nil
}

func putMember(tx *sql.Tx, room string, m RoomMember) error {
	_, err := tx.Exec(`INSERT INTO room_members (room, node, member, admin, admitted, name) VALUES (?,?,?,?,?,?)
		ON CONFLICT (room, node) DO UPDATE SET member = excluded.member, admin = excluded.admin,
		admitted = excluded.admitted, name = excluded.name`, room, m.Node, m.Member, m.Admin, m.Admitted, m.Name)
	return err
}

// RoomMembers returns a room's member cache, ordered by node. A room
// without a log has none.
func (rd *Reader) RoomMembers(room string) ([]RoomMember, error) {
	rows, err := rd.tx.Query(`SELECT node, member, admin, admitted, name FROM room_members WHERE room = ? ORDER BY node`, room)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RoomMember
	for rows.Next() {
		var m RoomMember
		if err := rows.Scan(&m.Node, &m.Member, &m.Admin, &m.Admitted, &m.Name); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// RoomMembers is Reader.RoomMembers in its own read transaction.
func (s *Store) RoomMembers(ctx context.Context, room string) (out []RoomMember, err error) {
	err = s.View(ctx, func(rd *Reader) error {
		out, err = rd.RoomMembers(room)
		return err
	})
	return out, err
}
