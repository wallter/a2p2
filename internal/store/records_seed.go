// Adding a room and registering an agent, which also finds the recent messages
// that were sent to that agent before.

package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

func (s *Store) AddRoom(ctx context.Context, id, label, createID string, now time.Time) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO rooms (id, label, create_id, gen)
			VALUES (?,?,?,1) ON CONFLICT (id) DO NOTHING`, id, label, createID)
		return err
	})
}

func (s *Store) Register(ctx context.Context, node, agent string, now time.Time) (bool, error) {
	_, fresh, err := s.RegisterWith(ctx, node, Agent{Label: agent}, now, false, LevelAll, nil)
	return fresh, err
}

func (s *Store) RegisterWith(ctx context.Context, node string, a Agent, now time.Time, keepRoute bool, defaultLevel string, undecided func(*Reader) (map[[2]string]bool, error)) (Agent, bool, error) {
	agent := a.Label
	fresh := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if a.ID != "" {
			var err error
			a, err = touchAgent(tx, a, now, keepRoute)
			if err != nil {
				return err
			}
		}
		res, err := tx.Exec(`INSERT INTO registrations (agent, since) VALUES (?, `+newestRow+`) ON CONFLICT DO NOTHING`, agent)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {

			stateOf(tx).inboxUnchanged = true
			return nil
		}
		fresh = true
		if defaultLevel != "" && defaultLevel != LevelAll {
			if _, err := tx.Exec(`INSERT OR IGNORE INTO levels (agent, room, level) VALUES (?,?,?)`,
				agent, DefaultLevelRoom, defaultLevel); err != nil {
				return err
			}
		}
		var skip map[[2]string]bool
		if undecided != nil {
			if skip, err = undecided(&Reader{tx: tx}); err != nil {
				return err
			}
		}
		left := make([][2]string, 0, len(skip))
		for k, is := range skip {
			if is {
				left = append(left, k)
			}
		}
		if _, err := tx.Exec(sqlNoPositions, agent, jsonText(left)); err != nil {
			return err
		}
		rooms, err := queryStrings(tx, `SELECT id FROM rooms WHERE gen > 0`)
		if err != nil {
			return err
		}
		for _, room := range rooms {
			readingChanged(tx, agent, room)
		}
		return s.seedAddressed(tx, node, agent, s.regWindow())
	})
	if err != nil {
		return Agent{}, false, err
	}
	return a, fresh, nil
}

// sqlNoPositions leaves a new agent without a position in the streams of the
// given rooms and authors.
const sqlNoPositions = `INSERT INTO cursors (agent, room, author, epoch, start, pos)
	SELECT ?1, s.room, s.author, s.epoch, 0, -1 FROM json_each(?2) j
	JOIN streams s ON s.room = j.value ->> 0 AND s.author = j.value ->> 1 WHERE s.contig > 0`

const RegisterWindow = 10000

const sqlNewestMessages = `SELECT room, author, epoch, seq, hdr, octet_length(sig) FROM records
	WHERE rowid > (SELECT max(rowid) FROM records) - ? AND kind = ?`

func (s *Store) regWindow() int {
	if s.registerWindow > 0 {
		return s.registerWindow
	}
	return RegisterWindow
}

func (s *Store) seedAddressed(tx *sql.Tx, node, agent string, window int) error {
	rows, err := tx.Query(sqlNewestMessages, window, string(core.KindMessage))
	if err != nil {
		return err
	}
	type key struct{ room, author, epoch string }
	first := map[key]int64{}
	want := core.Addressee{Node: node, Agent: agent}
	decoded := 0
	var decoder core.StoredRecordDecoder
	var hdr sql.RawBytes
	var sigLen int
	for rows.Next() {
		var k key
		var seq int64
		if err := rows.Scan(&k.room, &k.author, &k.epoch, &seq, &hdr, &sigLen); err != nil {
			rows.Close()
			return err
		}
		decoded++
		fields, _, _, err := decoder.Decode(hdr, sigLen, nil)
		if err != nil {
			rows.Close()
			return fmt.Errorf("stored record does not parse: %w", err)
		}
		if !slices.Contains(fields.To, want) {
			continue
		}
		if n, ok := first[k]; !ok || seq < n {
			first[k] = seq
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if s.seedAddressedHook != nil {
		s.seedAddressedHook(decoded)
	}
	for k, n := range first {

		if _, err := tx.Exec(`INSERT INTO cursors (agent, room, author, epoch, start, pos, early)
			SELECT ?1, room, author, epoch, contig, ?5, ?5 FROM streams
			WHERE room = ?2 AND author = ?3 AND epoch = ?4 AND contig > ?5
			ON CONFLICT DO NOTHING`, agent, k.room, k.author, k.epoch, n-1); err != nil {
			return err
		}
	}
	return nil
}
