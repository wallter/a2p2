package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// relaysStep is migration 20 (D95), the relays table: the labels the
// person reserved at a terminal as relays of their answers (a2p2 relay
// add), with when each was reserved. Local only: no row is ever sent.
const relaysStep = `
CREATE TABLE relays (
	label TEXT PRIMARY KEY,
	added INTEGER NOT NULL
);
`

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
	if e.Harness != "" {
		return "the label is registered by an agent of harness " + e.Harness
	}
	return "the label is reserved as " + e.Other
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
