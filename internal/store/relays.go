package store

import (
	"context"
	"database/sql"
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

// AddRelay reserves label as a relay at now. A label already reserved
// keeps its first time; added says whether this call reserved it.
func (s *Store) AddRelay(ctx context.Context, label string, now time.Time) (added bool, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO relays (label, added) VALUES (?, ?) ON CONFLICT (label) DO NOTHING`, label, ms(now))
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		added = n == 1
		return err
	})
	return added, err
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
