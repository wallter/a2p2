// The agents of this machine: when each registered, from where, and when it
// last made a call.

package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

type Agent struct {
	ID       string    `json:"id"`
	Label    string    `json:"label"`
	Harness  string    `json:"harness"`
	Cwd      string    `json:"cwd,omitempty"`
	LastSeen time.Time `json:"last_seen"`

	LastActive time.Time `json:"last_active"`

	Listening bool `json:"listening,omitempty"`
}

const ActiveEvery = time.Minute

// touchAgent registers an agent. That is no activity: last_active_at is only
// for calls the agent makes.
func touchAgent(tx *sql.Tx, a Agent, now time.Time, keepRoute bool) (Agent, error) {
	seen := ms(now)
	var active int64
	err := tx.QueryRow(`INSERT INTO agents (id, label, harness, cwd, first_seen_at, last_seen_at, last_active_at)
		VALUES (?,?,?,?,?,?,0)
		ON CONFLICT (id) DO UPDATE SET
			harness = CASE WHEN ? AND harness <> '' AND cwd <> '' THEN harness ELSE excluded.harness END,
			cwd = CASE WHEN ? AND harness <> '' AND cwd <> '' THEN cwd ELSE excluded.cwd END,
			last_seen_at = excluded.last_seen_at
		RETURNING harness, cwd, last_active_at`,
		a.ID, a.Label, a.Harness, a.Cwd, seen, seen, keepRoute, keepRoute).
		Scan(&a.Harness, &a.Cwd, &active)
	if err != nil {
		return Agent{}, err
	}
	a.LastSeen, a.LastActive = fromMS(seen), time.Time{}
	if active > 0 {
		a.LastActive = fromMS(active)
	}
	return a, nil
}

// MarkActive stores that the agent made a call.
func (s *Store) MarkActive(ctx context.Context, id string, now time.Time, every time.Duration) error {
	_, err := s.db.ExecContext(ctx, `UPDATE agents SET last_active_at = ? WHERE id = ? AND last_active_at < ?`,
		ms(now), id, ms(now.Add(-every)))
	return s.fault(err)
}

func (s *Store) Agents(ctx context.Context) ([]Agent, error) {
	out, err := queryAllCtx(ctx, s.db, `SELECT `+agentColumns+` FROM agents ORDER BY last_seen_at DESC, id`, func(rows *sql.Rows) (Agent, error) {
		a, _, err := scanAgent(rows)
		return a, err
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		return []Agent{}, nil
	}
	return out, nil
}

const agentColumns = "id, label, harness, cwd, last_seen_at, last_active_at"

func (s *Store) AgentByID(ctx context.Context, id string) (Agent, bool, error) {
	return scanAgent(s.db.QueryRowContext(ctx, "SELECT "+agentColumns+" FROM agents WHERE id = ?", id))
}

// AgentsIn returns the agents of harness registered in one of dirs, which are a
// folder and its parents: the deepest first, then the most recently seen, then
// the lowest ID.
func (s *Store) AgentsIn(ctx context.Context, harness string, dirs []string) ([]Agent, error) {
	if len(dirs) == 0 {
		return nil, nil
	}
	args := []any{harness}
	for _, d := range dirs {
		args = append(args, d)
	}
	return queryAllCtx(ctx, s.db, `SELECT `+agentColumns+` FROM agents WHERE harness = ? AND cwd <> ''
		AND cwd IN (?`+strings.Repeat(",?", len(dirs)-1)+`)
		ORDER BY length(CAST(cwd AS BLOB)) DESC, last_seen_at DESC, id`, func(rows *sql.Rows) (Agent, error) {
		a, _, err := scanAgent(rows)
		return a, err
	}, args...)
}

func scanAgent(row interface{ Scan(...any) error }) (a Agent, ok bool, err error) {
	var seen, active int64
	err = row.Scan(&a.ID, &a.Label, &a.Harness, &a.Cwd, &seen, &active)
	if errors.Is(err, sql.ErrNoRows) {
		return Agent{}, false, nil
	}
	if err != nil {
		return Agent{}, false, err
	}
	a.LastSeen = fromMS(seen)
	if active > 0 {
		a.LastActive = fromMS(active)
	}
	return a, true, nil
}

func (s *Store) FirstSeenWithoutReads(ctx context.Context, id string) (time.Time, bool, error) {
	var first int64
	err := s.db.QueryRowContext(ctx, `SELECT first_seen_at FROM agents WHERE id = ?
		AND NOT EXISTS (SELECT 1 FROM reads WHERE agent = agents.label)`, id).Scan(&first)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return fromMS(first), true, nil
}

func (rd *Reader) HasProfile(id string) (bool, error) {
	var found bool
	err := rd.tx.QueryRow("SELECT EXISTS (SELECT 1 FROM agents WHERE id = ?)", id).Scan(&found)
	return found, err
}
