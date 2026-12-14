package store

import (
	"context"
	"database/sql"
	"errors"
)

// AgentByID is the registered agent with id, by its key: one query. ok is
// false when there is none.
func (s *Store) AgentByID(ctx context.Context, id string) (a Agent, ok bool, err error) {
	var seen, active, first int64
	err = s.db.QueryRowContext(ctx, `SELECT id, label, harness, cwd, last_seen_at, last_active_at, first_seen_at FROM agents WHERE id = ?`, id).
		Scan(&a.ID, &a.Label, &a.Harness, &a.Cwd, &seen, &active, &first)
	if errors.Is(err, sql.ErrNoRows) {
		return Agent{}, false, nil
	}
	if err != nil {
		return Agent{}, false, err
	}
	a.LastSeen, a.FirstSeen = fromMS(seen), fromMS(first)
	if active > 0 {
		a.LastActive = fromMS(active)
	}
	return a, true, nil
}
