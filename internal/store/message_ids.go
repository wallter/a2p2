package store

import (
	"context"
	"strings"

	"github.com/wallter/a2p2/internal/core"
)

// Lowercase hex IDs with prefix p lie in [p, p+"g"). As for thread
// heads, +kind keeps the history index from displacing the ID range.
const messageRooms = heldRecords + " AND +r.kind = ?"

const messageIDsSQL = "SELECT r.room, r.id, r.author " + messageRooms + " AND r.id >= ? AND r.id < ?"

// MessageMatch carries only the fields needed for author visibility.
type MessageMatch struct{ ID, Author string }

// MessageIDs groups matches by room. Refuse a crowded prefix before
// filtering hidden authors, as soon as any room reaches the limit.
func (rd *Reader) MessageIDs(ctx context.Context, prefix string, limit int) (map[string][]MessageMatch, bool, error) {
	rows, err := rd.tx.QueryContext(ctx, messageIDsSQL, string(core.KindMessage), prefix, prefix+"g")
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	matches := make(map[string][]MessageMatch)
	for rows.Next() {
		var room string
		var m MessageMatch
		if err := rows.Scan(&room, &m.ID, &m.Author); err != nil {
			return nil, false, err
		}
		if len(matches[room])+1 >= limit {
			return nil, true, nil
		}
		matches[room] = append(matches[room], m)
	}
	return matches, false, rows.Err()
}

// ConflictingMessageIDs returns the IDs whose proposed prefix also
// names a different held message. The proposed ID itself may be absent
// (for example, a reply's missing parent). Count hidden authors here
// too, so the displayed ID stays unambiguous if they are readmitted.
func (s *Store) ConflictingMessageIDs(ctx context.Context, prefixes map[string]string) (map[string]bool, error) {
	if len(prefixes) == 0 {
		return nil, nil
	}
	const batch = 256
	shared := make(map[string]bool)
	err := s.View(ctx, func(rd *Reader) error {
		args := make([]any, 0, min(len(prefixes), batch)*3+1)
		remaining := len(prefixes)
		for id, p := range prefixes {
			args = append(args, id, p, p+"g")
			remaining--
			if len(args) < batch*3 && remaining > 0 {
				continue
			}
			q := conflictingIDsSQL(len(args) / 3)
			rows, err := rd.tx.QueryContext(ctx, q, append(args, string(core.KindMessage))...)
			if err != nil {
				return err
			}
			for rows.Next() {
				var other string
				if err := rows.Scan(&other); err != nil {
					rows.Close()
					return err
				}
				shared[other] = true
			}
			if err := rows.Err(); err != nil {
				return err
			}
			args = args[:0]
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return shared, nil
}

func conflictingIDsSQL(n int) string {
	return "WITH candidates(id, lo, hi) AS (VALUES (?,?,?)" + strings.Repeat(",(?,?,?)", n-1) + `)
		SELECT c.id FROM candidates c WHERE EXISTS (
			SELECT 1 ` + messageRooms + `
			AND r.id >= c.lo AND r.id < c.hi AND r.id <> c.id)`
}
