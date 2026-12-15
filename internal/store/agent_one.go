package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
)

const agentColumns = "id, label, harness, cwd, last_seen_at, last_active_at, first_seen_at"

// AgentByID returns the registered agent with id, if there is one.
func (s *Store) AgentByID(ctx context.Context, id string) (Agent, bool, error) {
	return scanAgent(s.db.QueryRowContext(ctx, "SELECT "+agentColumns+" FROM agents WHERE id = ?", id))
}

// AgentForHook finds the closest registered directory of this harness.
// A named hook looks up only its own id. Without a name, prefer the
// deepest directory and break ties in Agents order. Match the separator
// literally (including roots that already end in one), never a pattern.
func (s *Store) AgentForHook(ctx context.Context, harness, cwd, id string) (Agent, bool, error) {
	const sep = string(filepath.Separator)
	q := `SELECT ` + agentColumns + ` FROM agents WHERE harness = ? AND cwd <> ''
		AND (cwd = ? OR instr(?, CASE WHEN substr(cwd, -1) = ? THEN cwd ELSE cwd || ? END) = 1)`
	if id != "" {
		return scanAgent(s.db.QueryRowContext(ctx, q+" AND id = ?", harness, cwd, cwd, sep, sep, id))
	}
	return scanAgent(s.db.QueryRowContext(ctx, q+`
		ORDER BY length(CAST(cwd AS BLOB)) DESC, last_seen_at DESC, id LIMIT 1`, harness, cwd, cwd, sep, sep))
}

func scanAgent(row interface{ Scan(...any) error }) (a Agent, ok bool, err error) {
	var seen, active, first int64
	err = row.Scan(&a.ID, &a.Label, &a.Harness, &a.Cwd, &seen, &active, &first)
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
