package store

// file_obs rows: a peer's dated answer about a file of a message,
// recorded and read back.

import (
	"context"
	"database/sql"
	"time"
)

// FileObs returns the dated answers about sha for msg, by peer.
func (rd *Reader) FileObs(room, msg, sha string) ([]FileObs, error) {
	rows, err := rd.tx.Query(`SELECT peer, answer, at FROM file_obs WHERE room = ? AND msg = ? AND sha256 = ? ORDER BY peer`, room, msg, sha)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FileObs
	for rows.Next() {
		var o FileObs
		var at int64
		if err := rows.Scan(&o.Peer, &o.Answer, &at); err != nil {
			return nil, err
		}
		o.At = fromMS(at)
		out = append(out, o)
	}
	return out, rows.Err()
}

// NoteFileObs records a peer's dated answer about sha for msg.
func (s *Store) NoteFileObs(ctx context.Context, room, msg, sha, peer, answer string, at time.Time) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO file_obs (room, msg, sha256, peer, answer, at) VALUES (?,?,?,?,?,?)
			ON CONFLICT (room, msg, sha256, peer) DO UPDATE SET answer = excluded.answer, at = excluded.at`,
			room, msg, sha, peer, answer, ms(at))
		return err
	})
}
