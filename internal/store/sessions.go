// The name each harness session goes by.

package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// SessionRetention is how long the name of a session nobody uses is kept.
const SessionRetention = 30 * 24 * time.Hour

// SessionName is the label the session "<harness>:<id>" goes by, and whether it
// was chosen (named) or only derived. A session without a row has the label "".
// Asking is a use of the session, noted once a day.
func (s *Store) SessionName(ctx context.Context, session string, now time.Time) (label string, named bool, err error) {
	var used int64
	old := ms(now.Add(-24 * time.Hour))
	err = s.db.QueryRowContext(ctx, `SELECT label, named, used_at FROM sessions WHERE session = ?`, session).Scan(&label, &named, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil || used >= old {
		return label, named, err
	}
	if s.testHook != nil {
		err = s.testHook("session:renew")
	}
	return label, named, errors.Join(err, s.tx(ctx, func(tx *sql.Tx) error { // not the name: it may be another by now
		stateOf(tx).inboxUnchanged = true
		_, err := tx.Exec(`UPDATE sessions SET used_at = ? WHERE session = ? AND used_at < ?`, ms(now), session, old)
		return err
	}))
}

// NameSession gives a session the name chosen for it, in place of any other.
func (s *Store) NameSession(ctx context.Context, session, label string, now time.Time) error {
	return s.nameSession(ctx, session, label, true, now, "")
}

// OfferSessionName names a session that has no chosen name: a derived one, or
// that of the session before it. A name chosen meanwhile stays.
func (s *Store) OfferSessionName(ctx context.Context, session, label string, named bool, now time.Time) error {
	return s.nameSession(ctx, session, label, named, now, " WHERE NOT named")
}

func (s *Store) nameSession(ctx context.Context, session, label string, named bool, now time.Time, unless string) error {
	if session == "" || label == "" {
		return errors.New("store: a session's name needs a session and a label")
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		stateOf(tx).inboxUnchanged = true
		_, err := tx.Exec(`INSERT INTO sessions (session, label, named, used_at) VALUES (?,?,?,?)
			ON CONFLICT (session) DO UPDATE SET label = excluded.label, named = excluded.named, used_at = excluded.used_at`+unless,
			session, label, named, ms(now))
		return err
	})
}

// ForgetUnused takes back the registration of an agent of node that never sent,
// listed or skipped a message and has no level of its own. Registered again, it
// gets what names it (seedAddressed), so no mail to it is lost.
func (s *Store) ForgetUnused(ctx context.Context, node, id, label string) (forgotten bool, err error) {
	var used bool
	err = s.tx(ctx, func(tx *sql.Tx) error {
		stateOf(tx).inboxLabel = label
		if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM shown WHERE agent = ?1) OR EXISTS (SELECT 1 FROM reads WHERE agent = ?1)
			OR EXISTS (SELECT 1 FROM skips WHERE agent = ?1)
			OR EXISTS (SELECT 1 FROM levels WHERE agent = ?1 AND NOT (room = ?3 AND level = ?4)) OR EXISTS (SELECT 1 FROM records WHERE author = ?2 AND agent = ?1)`,
			label, node, DefaultLevelRoom, LevelAddressed).Scan(&used); err != nil || used {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM agents WHERE id = ?`, id); err != nil {
			return err
		}
		for _, table := range []string{"registrations", "cursors", "levels", "read_heads"} {
			if _, err := tx.Exec(`DELETE FROM `+table+` WHERE agent = ?`, label); err != nil {
				return err
			}
		}
		return nil
	})
	return err == nil && !used, err
}

func pruneSessions(tx *sql.Tx, now time.Time) error {
	_, err := tx.Exec(`DELETE FROM sessions WHERE used_at <= ?`, ms(now.Add(-SessionRetention)))
	return err
}

// SessionLabels gives the label of each session that has one. Unlike
// SessionName it is no use of a session and writes nothing.
func (s *Store) SessionLabels(ctx context.Context, sessions []string) (map[string]string, error) {
	out := map[string]string{}
	if len(sessions) == 0 {
		return out, nil
	}
	args := make([]any, len(sessions))
	for i, id := range sessions {
		args[i] = id
	}
	rows, err := queryAllCtx(ctx, s.db, `SELECT session, label FROM sessions WHERE session IN (?`+strings.Repeat(",?", len(sessions)-1)+`)`,
		func(rows *sql.Rows) (r [2]string, err error) { return r, rows.Scan(&r[0], &r[1]) }, args...)
	for _, r := range rows {
		out[r[0]] = r[1]
	}
	return out, err
}
