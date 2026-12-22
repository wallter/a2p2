package store

import (
	"context"
	"slices"
	"strings"
)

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

// RecordsWithPrefix is the room of each held record, of any kind, whose id
// starts with prefix; more than limit of them are cut there.
func (rd *Reader) RecordsWithPrefix(ctx context.Context, prefix string, limit int) (map[string]string, error) {
	rows, err := rd.tx.QueryContext(ctx, "SELECT r.id, r.room "+heldRecords+" AND r.id >= ? AND r.id < ? LIMIT ?", prefix, prefix+"g", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := map[string]string{}
	for rows.Next() {
		var id, room string
		if err := rows.Scan(&id, &room); err != nil {
			return nil, err
		}
		found[id] = room
	}
	return found, rows.Err()
}

const heldRecords = `FROM rooms h CROSS JOIN records r
		WHERE h.create_id <> '' AND h.left_at = 0 AND r.room = h.id`

func recordRoomsSQL(n int) string {
	return "SELECT r.id, r.room " + heldRecords + " AND r.id IN (?" + strings.Repeat(",?", n-1) + ")"
}
