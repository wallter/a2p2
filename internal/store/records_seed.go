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
		res, err := tx.Exec(`INSERT INTO rooms (id, label, create_id, gen)
			VALUES (?,?,?,1) ON CONFLICT (id) DO NOTHING`, id, label, createID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		rows, err := tx.Query(`SELECT agent FROM registrations`)
		if err != nil {
			return err
		}
		var agents []string
		for rows.Next() {
			var a string
			if err := rows.Scan(&a); err != nil {
				rows.Close()
				return err
			}
			agents = append(agents, a)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, a := range agents {
			if err := seedCursors(tx, a, id, currentEnd); err != nil {
				return err
			}
		}
		return nil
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
		res, err := tx.Exec(`INSERT INTO registrations (agent) VALUES (?) ON CONFLICT DO NOTHING`, agent)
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
		if _, err := tx.Exec(sqlSeedNewAgent, agent, jsonText(left)); err != nil {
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

// sqlSeedNewAgent sets a new agent's cursors to the end of every stream but those
// of the given rooms and authors.
const sqlSeedNewAgent = `INSERT INTO cursors (agent, room, author, epoch, start, pos)
	SELECT ?1, s.room, s.author, s.epoch, s.contig, s.contig FROM streams s JOIN rooms r ON r.id = s.room
	WHERE r.gen > 0 AND s.contig > 0
	AND (s.room, s.author) NOT IN (SELECT value ->> 0, value ->> 1 FROM json_each(?2))
	ON CONFLICT DO NOTHING`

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

		if _, err := tx.Exec(`UPDATE cursors SET pos = ?, early = ? WHERE agent = ? AND room = ? AND author = ? AND epoch = ?
			AND pos = start AND early IS NULL AND start >= ?`, n-1, n-1, agent, k.room, k.author, k.epoch, n); err != nil {
			return err
		}
	}
	return nil
}

func currentEnd(s Stream) int64 { return s.Contig }

func seedCursors(tx *sql.Tx, agent, room string, frontier func(Stream) int64) error {
	ss, err := (&Reader{tx: tx}).streamRows(room)
	if err != nil {
		return err
	}
	for _, st := range ss {
		n := frontier(st)
		if n <= 0 {
			continue
		}
		res, err := tx.Exec(`INSERT INTO cursors (agent, room, author, epoch, start, pos) VALUES (?,?,?,?,?,?)
			ON CONFLICT DO NOTHING`, agent, room, st.Author, st.Epoch, n, n)
		if err != nil {
			return err
		}
		if set, err := res.RowsAffected(); err != nil {
			return err
		} else if set > 0 {
			readingChanged(tx, agent, room)
		}
	}
	return nil
}
