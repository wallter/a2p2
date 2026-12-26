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
CREATE TABLE clock (one INTEGER PRIMARY KEY CHECK (one = 1), wall INTEGER NOT NULL, waited INTEGER NOT NULL,
	ahead INTEGER NOT NULL);
`

// ClockMark is what the machine last took its clock for, and how long it has
// run since the clock shows something else.
type ClockMark struct {
	Wall   time.Time // zero: never kept
	Waited time.Duration
	Ahead  time.Duration // how far the clock is off, at the least, since the wait began
}

func (s *Store) ClockMark(ctx context.Context) (ClockMark, error) {
	var wall, waited, ahead int64
	err := s.db.QueryRowContext(ctx, `SELECT wall, waited, ahead FROM clock`).Scan(&wall, &waited, &ahead)
	if errors.Is(err, sql.ErrNoRows) {
		return ClockMark{}, nil
	}
	return ClockMark{Wall: fromMS(wall), Waited: time.Duration(waited) * time.Millisecond, Ahead: time.Duration(ahead) * time.Millisecond}, err
}

// SetClockMark tells no reader that something changed.
func (s *Store) SetClockMark(ctx context.Context, m ClockMark) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		stateOf(tx).nothing = true
		_, err := tx.Exec(`INSERT INTO clock (one, wall, waited, ahead) VALUES (1, ?, ?, ?)
			ON CONFLICT (one) DO UPDATE SET wall = excluded.wall, waited = excluded.waited, ahead = excluded.ahead`,
			ms(m.Wall), m.Waited.Milliseconds(), m.Ahead.Milliseconds())
		return err
	})
}
