package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// clockStep brings a home of version 30 to 31: the clock that text was last
// deleted by, to notice a clock that jumped.
const clockStep = `
CREATE TABLE clock (one INTEGER PRIMARY KEY CHECK (one = 1), wall INTEGER NOT NULL, waited INTEGER NOT NULL);
`

// ClockMark is what the machine last took its clock for, and how long it has
// run since the clock shows something else.
type ClockMark struct {
	Wall   time.Time // zero: never kept
	Waited time.Duration
}

func (s *Store) ClockMark(ctx context.Context) (ClockMark, error) {
	var wall, waited int64
	err := s.db.QueryRowContext(ctx, `SELECT wall, waited FROM clock`).Scan(&wall, &waited)
	if errors.Is(err, sql.ErrNoRows) {
		return ClockMark{}, nil
	}
	return ClockMark{Wall: fromMS(wall), Waited: time.Duration(waited) * time.Millisecond}, err
}

// SetClockMark tells no reader that something changed.
func (s *Store) SetClockMark(ctx context.Context, m ClockMark) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		stateOf(tx).nothing = true
		_, err := tx.Exec(`INSERT INTO clock (one, wall, waited) VALUES (1, ?, ?)
			ON CONFLICT (one) DO UPDATE SET wall = excluded.wall, waited = excluded.waited`, ms(m.Wall), m.Waited.Milliseconds())
		return err
	})
}
