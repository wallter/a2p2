package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// SessionRetention is how long the name of a session nobody uses is kept.
const SessionRetention = 30 * 24 * time.Hour

const sessionsStep = `
CREATE TABLE sessions (session TEXT PRIMARY KEY, label TEXT NOT NULL, named INTEGER NOT NULL, used_at INTEGER NOT NULL);
ALTER TABLE shown ADD COLUMN how INTEGER NOT NULL DEFAULT 0;
`

// SessionName is the label the session "<harness>:<id>" goes by, and whether it
// was chosen (named) or only derived. A session without a row has the label "".
func (s *Store) SessionName(ctx context.Context, session string) (label string, named bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT label, named FROM sessions WHERE session = ?`, session).Scan(&label, &named)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return label, named, err
}

// NameSession stores the label of a session and that it is in use now. A
// derived label never replaces a chosen one: such a call only renews the use.
func (s *Store) NameSession(ctx context.Context, session, label string, named bool, now time.Time) error {
	if session == "" || label == "" {
		return errors.New("store: a session's name needs a session and a label")
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		stateOf(tx).inboxUnchanged = true
		_, err := tx.Exec(`INSERT INTO sessions (session, label, named, used_at) VALUES (?,?,?,?)
			ON CONFLICT (session) DO UPDATE SET
				label = CASE WHEN excluded.named >= named THEN excluded.label ELSE label END,
				named = max(named, excluded.named), used_at = excluded.used_at`, session, label, named, ms(now))
		return err
	})
}

func pruneSessions(tx *sql.Tx, now time.Time) error {
	_, err := tx.Exec(`DELETE FROM sessions WHERE used_at <= ?`, ms(now.Add(-SessionRetention)))
	return err
}
