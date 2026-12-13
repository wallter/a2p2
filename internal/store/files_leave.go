package store

// Leaving a room: every file row of it dropped and its paths queued for
// deletion.

import (
	"database/sql"
	"time"
)

// leaveFiles drops every file row of a room being left and queues its
// paths: nothing of it may be kept.
func leaveFiles(tx *sql.Tx, room string, now time.Time) error {
	for _, q := range []struct{ sql, kind string }{
		{`SELECT '', sha256, size, '', '' FROM files WHERE room = ?`, "blob"}, // counted until removed
		{`SELECT msg, sha256, size, '', '' FROM file_parts WHERE room = ?`, "part"},
		{`SELECT msg, sha256, size, path, ident FROM file_copies WHERE room = ?`, "copy"},
		{`SELECT id, '', 0, '', '' FROM requests WHERE room = ? AND kind = 'send_files' AND state = 'pending'`, "stage"},
	} {
		rows, err := tx.Query(q.sql, room)
		if err != nil {
			return err
		}
		var ts []trashRow
		for rows.Next() {
			var t trashRow
			if err := rows.Scan(&t.msg, &t.sha, &t.size, &t.path, &t.ident); err != nil {
				rows.Close()
				return err
			}
			ts = append(ts, t)
		}
		rows.Close()
		for _, t := range ts {
			rel := t.path
			switch q.kind {
			case "blob":
				rel = blobRel(room, t.sha)
			case "part":
				rel = partRel(room, t.msg, t.sha)
			case "stage":
				rel = stageDirRel(t.msg)
			}
			if q.kind == "stage" {
				_, t.size = stageSize(tx, t.msg)
			}
			if err := trash(tx, rel, q.kind, room, t.msg, t.sha, t.size, t.ident, now); err != nil {
				return err
			}
		}
	}
	for _, q := range []string{`DELETE FROM files WHERE room = ?`, `DELETE FROM file_parts WHERE room = ?`,
		`DELETE FROM file_for WHERE room = ?`, `DELETE FROM file_obs WHERE room = ?`, `DELETE FROM file_wants WHERE room = ?`,
		`DELETE FROM file_lists WHERE room = ?`, `DELETE FROM file_copies WHERE room = ?`, `DELETE FROM file_sets WHERE room = ?`,
		`DELETE FROM file_items WHERE room = ?`, `DELETE FROM room_files WHERE room = ?`} {
		if _, err := tx.Exec(q, room); err != nil {
			return err
		}
	}
	return nil
}
