package store

import "strings"

// PlainUnread returns the candidate IDs with neither a read (message or
// expiry notice) nor a referring record. A positive match saves three
// separate lookups. Other candidates need the normal per-record checks.
// The caller supplies one bounded batch of message IDs from this reader.
func (rd *Reader) PlainUnread(agent, room, expiredPrefix string, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	args := make([]any, 0, len(ids)+4)
	for _, id := range ids {
		args = append(args, id)
	}
	args = append(args, agent, room, expiredPrefix, room)
	rows, err := rd.tx.Query(plainUnreadSQL(len(ids)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func plainUnreadSQL(n int) string {
	return "WITH candidates(id) AS (VALUES (?)" + strings.Repeat(",(?)", n-1) + `)
		SELECT id FROM candidates c
		WHERE NOT EXISTS (SELECT 1 FROM reads WHERE agent=? AND room=? AND key IN (c.id, ? || c.id))
		AND NOT EXISTS (SELECT 1 FROM records WHERE room=? AND ref=c.id)`
}
