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

// LatestAgents returns up to limit registrations in RecentAgents order,
// without working directories. Count and page share one SQLite snapshot.
// The caller applies the age cutoff using its own clock.
func (s *Store) LatestAgents(ctx context.Context, limit int) ([]Agent, int, error) {
	if limit < 1 {
		return nil, 0, errors.New("agent limit must be positive")
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,label,harness,last_seen_at,last_active_at,
 (SELECT count(*) FROM agents) FROM agents
 ORDER BY max(last_seen_at,last_active_at) DESC, last_seen_at DESC, id LIMIT ?`, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var agents []Agent
	var total int
	for rows.Next() {
		var a Agent
		var seen, active int64
		if err := rows.Scan(&a.ID, &a.Label, &a.Harness, &seen, &active, &total); err != nil {
			return nil, 0, err
		}
		a.LastSeen = fromMS(seen)
		if active > 0 {
			a.LastActive = fromMS(active)
		}
		agents = append(agents, a)
	}
	return agents, total - len(agents), rows.Err()
}
