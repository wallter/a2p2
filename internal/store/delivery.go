package store

import (
	"encoding/json"

	"github.com/wallter/a2p2/internal/wire"
)

// RecentDelivery looks at the original versions sent by one local writer.
// A replacement or withdrawal gets the full trace instead of a stale badge.
// Seek by records_writers, reads and records_ref, even in a busy room.
func (rd *Reader) RecentDelivery(room, self, writer string) (map[string]string, error) {
	rows, err := rd.tx.Query(`WITH recent AS (
 SELECT id,epoch,seq,hdr FROM records
 WHERE room=?1 AND author=?2 AND agent=?3 AND kind='message'
 ORDER BY created DESC LIMIT 50)
 SELECT id,epoch,seq,
 EXISTS (SELECT 1 FROM records h WHERE h.room=?1 AND h.ref=m.id AND h.kind='handled' AND h.effect='ok'),
 EXISTS (SELECT 1 FROM json_each(CAST(m.hdr AS TEXT),'$.to') t
   WHERE json_extract(t.value,'$.node')=?2 AND EXISTS (
     SELECT 1 FROM reads r WHERE r.agent=json_extract(t.value,'$.agent') AND r.room=?1 AND r.key=m.id AND r.version=m.id))
 FROM recent m WHERE NOT EXISTS (
 SELECT 1 FROM records e WHERE e.room=?1 AND e.ref=m.id AND e.kind IN ('replace','withdraw') AND e.effect='ok')`, room, self, writer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	type position struct {
		id, epoch string
		seq       int64
	}
	var pending []position
	for rows.Next() {
		var m position
		var handled, read bool
		if err := rows.Scan(&m.id, &m.epoch, &m.seq, &handled, &read); err != nil {
			return nil, err
		}
		switch {
		case handled:
			out[m.id] = "handled"
		case read:
			out[m.id] = "read"
		default:
			out[m.id] = "saved"
			pending = append(pending, m)
		}
	}
	if err := rows.Err(); err != nil || len(pending) == 0 {
		return out, err
	}
	// Decode each peer report once for the whole batch.
	reports, err := rd.tx.Query("SELECT detail FROM observed WHERE room=? AND author=? AND peer!=? AND detail IS NOT NULL", room, self, self)
	if err != nil {
		return nil, err
	}
	defer reports.Close()
	for reports.Next() {
		var data []byte
		if err := reports.Scan(&data); err != nil {
			return nil, err
		}
		var streams []wire.StreamDetail
		if err := json.Unmarshal(data, &streams); err != nil {
			continue // one unreadable report says nothing about other peers
		}
		for _, m := range pending {
			if HoldsText(streams, m.epoch, m.seq) {
				out[m.id] = "copied"
			}
		}
	}
	return out, reports.Err()
}
