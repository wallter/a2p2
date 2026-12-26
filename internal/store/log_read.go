package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const logRoomsQuery = `SELECT id, label, create_id, gen, left_at FROM rooms
	WHERE create_id != '' AND left_at = 0 ORDER BY id`

func scanLogRooms(rows *sql.Rows) ([]LogRoom, error) {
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

func (s *Store) LogRooms(ctx context.Context) ([]LogRoom, error) {
	rows, err := s.db.QueryContext(ctx, logRoomsQuery)
	if err != nil {
		return nil, err
	}
	return scanLogRooms(rows)
}

func (rd *Reader) LogRooms() ([]LogRoom, error) {
	rows, err := rd.tx.Query(logRoomsQuery)
	if err != nil {
		return nil, err
	}
	return scanLogRooms(rows)
}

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

func (s *Store) ReplaceMembers(ctx context.Context, room string, members []RoomMember, now time.Time) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := replaceMembers(tx, room, members); err != nil {
			return err
		}
		return endUnshared(tx, now)
	})
}

func replaceMembers(tx *sql.Tx, room string, members []RoomMember) error {
	streamsChanged(tx, room)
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

func (s *Store) RoomMembers(ctx context.Context, room string) (out []RoomMember, err error) {
	err = s.View(ctx, func(rd *Reader) error {
		out, err = rd.RoomMembers(room)
		return err
	})
	return out, err
}

func (s *Store) RoomGen(ctx context.Context, room string) (gen int64, held bool, err error) {
	var leftAt int64
	var create string
	err = s.db.QueryRowContext(ctx, `SELECT gen, left_at, create_id FROM rooms WHERE id = ?`, room).Scan(&gen, &leftAt, &create)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return gen, err == nil && leftAt == 0 && create != "", err
}
