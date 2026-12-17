package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"time"
)

const agentColumns = "id, label, harness, cwd, last_seen_at, last_active_at"

func (s *Store) AgentByID(ctx context.Context, id string) (Agent, bool, error) {
	return scanAgent(s.db.QueryRowContext(ctx, "SELECT "+agentColumns+" FROM agents WHERE id = ?", id))
}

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

func (s *Store) AgentHarnesses(ctx context.Context, ids []string) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT label,harness FROM agents
		WHERE id IN (SELECT value FROM json_each(?))`, jsonText(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]string, len(ids))
	for rows.Next() {
		var label, harness string
		if err := rows.Scan(&label, &harness); err != nil {
			return nil, err
		}
		out[label] = harness
	}
	return out, rows.Err()
}
