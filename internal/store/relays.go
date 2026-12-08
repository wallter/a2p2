package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// relaysStep is migration 20 (D95). relays: the labels the person
// reserved at a terminal as relays of their answers (a2p2 relay add), with
// when each was reserved. relay_marks: the records this machine wrote as a
// reserved relay, decided in the transaction that stored each one (the
// label reserved and its agent registered with harness relay then), so
// the mark is a fact of publication. Local only: no row is ever sent.
//
// Before D95 any harness name was accepted, relay included, so an agent
// row of harness relay may predate the step. It is renamed relay-pre-d95:
// a label such a row holds then counts as an ordinary agent's, and cannot
// be reserved, since that agent's session would keep writing under it.
const relaysStep = `
UPDATE agents SET harness = 'relay-pre-d95' WHERE harness = 'relay';
CREATE TABLE relays (
	label TEXT PRIMARY KEY,
	added INTEGER NOT NULL
);
CREATE TABLE relay_marks (
	room   TEXT NOT NULL,
	record TEXT NOT NULL,
	label  TEXT NOT NULL,
	PRIMARY KEY (room, record)
);
`

// RelayHarness is the harness a reserved relay label registers with.
const RelayHarness = "relay"

// markRelay records, in the transaction that stores r (written here),
// that r is a reserved relay's: its agent's label is reserved now and the
// agent is registered with harness relay now.
// The agents table holds only this machine's agents, one per label.
func markRelay(tx *sql.Tx, r *core.VerifiedRecord) error {
	f := r.Fields()
	if f.Agent == "" {
		return nil
	}
	var x int
	switch err := tx.QueryRow(`SELECT 1 FROM relays JOIN agents ON agents.label = relays.label
		WHERE relays.label = ? AND agents.harness = ?`, f.Agent, RelayHarness).Scan(&x); {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return err
	}
	_, err := tx.Exec(`INSERT INTO relay_marks (room, record, label) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`, f.Room, r.ID(), f.Agent)
	return err
}

// relayRegister refuses, in tx, label to harness unless they agree with
// the reservations: see TouchAgent.
func relayRegister(tx *sql.Tx, label, harness string) error {
	var reserved string
	switch err := tx.QueryRow(`SELECT label FROM relays WHERE label = ? COLLATE NOCASE`, label).Scan(&reserved); {
	case errors.Is(err, sql.ErrNoRows):
		if harness == RelayHarness {
			return &ErrRelayTaken{}
		}
		return nil
	case err != nil:
		return err
	}
	if harness != RelayHarness || reserved != label {
		return &ErrRelayTaken{Other: reserved}
	}
	return nil
}

// RoomRecord names one record of one room.
type RoomRecord struct{ Room, Record string }

// RelayMarks returns, of the records given, those a reserved relay wrote
// (markRelay), with its label, read in one transaction.
func (s *Store) RelayMarks(ctx context.Context, records []RoomRecord) (map[RoomRecord]string, error) {
	out := map[RoomRecord]string{}
	if len(records) == 0 {
		return out, nil
	}
	err := s.View(ctx, func(rd *Reader) error {
		st, err := rd.tx.PrepareContext(ctx, `SELECT label FROM relay_marks WHERE room = ? AND record = ?`)
		if err != nil {
			return err
		}
		defer st.Close()
		for _, k := range records {
			var l string
			switch err := st.QueryRowContext(ctx, k.Room, k.Record).Scan(&l); {
			case err == nil:
				out[k] = l
			case !errors.Is(err, sql.ErrNoRows):
				return err
			}
		}
		return nil
	})
	return out, err
}

// Relay is a reserved relay label and when it was reserved.
type Relay struct {
	Label string
	Added time.Time
}

// ErrRelayTaken: the label differs only in case from a reserved one, or
// an agent registered it with another harness than relay (Taken says
// which).
type ErrRelayTaken struct{ Other, Harness string }

func (e *ErrRelayTaken) Error() string {
	switch {
	case e.Other == "" && e.Harness == "":
		return "the label is not reserved as a relay"
	case e.Harness != "":
		return "the label is registered by an agent of harness " + e.Harness
	}
	return "the label is reserved as the relay " + e.Other
}

// AddRelay reserves label as a relay at now, in one transaction. It is
// refused (ErrRelayTaken) when another reservation differs from label only
// in case, or when any agent registered label, in any case, with another
// harness than relay: that agent keeps its id, and so would write as the
// relay. A label already reserved keeps its first time; added says
// whether this call reserved it, and r is the row as stored.
func (s *Store) AddRelay(ctx context.Context, label, relayHarness string, now time.Time) (r Relay, added bool, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		var other string
		switch err := tx.QueryRow(`SELECT label FROM relays WHERE label = ? COLLATE NOCASE AND label != ?`, label, label).Scan(&other); {
		case err == nil:
			return &ErrRelayTaken{Other: other}
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		var h string
		switch err := tx.QueryRow(`SELECT harness FROM agents WHERE label = ? COLLATE NOCASE AND harness != ? LIMIT 1`, label, relayHarness).Scan(&h); {
		case err == nil:
			return &ErrRelayTaken{Harness: h}
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		res, err := tx.Exec(`INSERT INTO relays (label, added) VALUES (?, ?) ON CONFLICT (label) DO NOTHING`, label, ms(now))
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		added = n == 1
		var at int64
		if err := tx.QueryRow(`SELECT added FROM relays WHERE label = ?`, label).Scan(&at); err != nil {
			return err
		}
		r = Relay{Label: label, Added: fromMS(at)}
		return nil
	})
	return r, added, err
}

// RemoveRelay ends the reservation of label; removed says whether it was
// reserved.
func (s *Store) RemoveRelay(ctx context.Context, label string) (removed bool, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`DELETE FROM relays WHERE label = ?`, label)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		removed = n == 1
		return err
	})
	return removed, err
}

// Relays lists the reserved relay labels by label.
func (s *Store) Relays(ctx context.Context) ([]Relay, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT label, added FROM relays ORDER BY label`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Relay{}
	for rows.Next() {
		var r Relay
		var at int64
		if err := rows.Scan(&r.Label, &at); err != nil {
			return nil, err
		}
		r.Added = fromMS(at)
		out = append(out, r)
	}
	return out, rows.Err()
}
