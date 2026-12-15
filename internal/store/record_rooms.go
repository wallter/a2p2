package store

import (
	"context"
	"slices"
	"strings"
)

// RecordRooms finds the held room for each exact record ID in a
// single snapshot. As in LogRooms, the first room in ID order wins.
// This lookup only routes a key. Visibility is decided in the room.
func (s *Store) RecordRooms(ctx context.Context, ids []string) (map[string]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	found := make(map[string]string)
	err := s.View(ctx, func(rd *Reader) error {
		for batch := range slices.Chunk(ids, 256) {
			args := make([]any, len(batch))
			for i, id := range batch {
				args[i] = id
			}
			rows, err := rd.tx.Query(recordRoomsSQL(len(batch)), args...)
			if err != nil {
				return err
			}
			for rows.Next() {
				var id, room string
				if err := rows.Scan(&id, &room); err != nil {
					rows.Close()
					return err
				}
				if prev, ok := found[id]; !ok || room < prev {
					found[id] = room
				}
			}
			if err := rows.Err(); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return found, nil
}

// Keep rooms on the outside of the join so SQLite can seek both
// columns of the (room, id) index without reading any signed bodies.
const heldRecords = `FROM rooms h CROSS JOIN records r
		WHERE h.create_id <> '' AND h.left_at = 0 AND r.room = h.id`

func recordRoomsSQL(n int) string {
	return "SELECT r.id, r.room " + heldRecords + " AND r.id IN (?" + strings.Repeat(",?", n-1) + ")"
}
