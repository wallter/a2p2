package store

import (
	"context"
	"database/sql"
	"errors"
)

const (
	LevelAll       = "all"
	LevelAddressed = "addressed"
	LevelNone      = "none"

	DefaultLevelRoom = ""
)

func ValidLevel(l string) bool { return l == LevelAll || l == LevelAddressed || l == LevelNone }

type AgentLevel struct {
	Agent string `json:"agent"`
	Room  string `json:"room"`
	Level string `json:"level"`
}

type LevelPlan struct {
	Level string
	Skip  []string
}

func (rd *Reader) Level(agent, room string) (string, error) {
	var l string
	err := rd.tx.QueryRow(`SELECT level FROM levels WHERE agent = ? AND room = ?`, agent, room).Scan(&l)
	if errors.Is(err, sql.ErrNoRows) && room != DefaultLevelRoom {
		err = rd.tx.QueryRow(`SELECT level FROM levels WHERE agent = ? AND room = ''`, agent).Scan(&l)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return LevelAll, nil
	}
	return l, err
}

func (rd *Reader) Skips(agent, room string) (map[string]bool, error) {
	rows, err := rd.tx.Query(`SELECT msg FROM skips WHERE agent = ? AND room = ?`, agent, room)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			return nil, err
		}
		out[m] = true
	}
	return out, rows.Err()
}

func (s *Store) SetLevel(ctx context.Context, agent, room string, plan func(*Reader) (LevelPlan, error)) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		p, err := plan(&Reader{tx: tx})
		if err != nil {
			return err
		}
		if !ValidLevel(p.Level) {
			return errors.New("store: not a level: " + p.Level)
		}
		stateOf(tx).inboxLabel = agent
		for _, m := range p.Skip {
			if _, err := tx.Exec(`INSERT INTO skips (agent, room, msg) VALUES (?,?,?) ON CONFLICT DO NOTHING`,
				agent, room, m); err != nil {
				return err
			}
		}
		var def string
		err = tx.QueryRow(`SELECT level FROM levels WHERE agent = ? AND room = ''`, agent).Scan(&def)
		if errors.Is(err, sql.ErrNoRows) {
			def = LevelAll
			err = nil
		}
		if err != nil {
			return err
		}
		if p.Level == def {
			_, err = tx.Exec(`DELETE FROM levels WHERE agent = ? AND room = ?`, agent, room)
			return err
		}
		_, err = tx.Exec(`INSERT INTO levels (agent, room, level) VALUES (?,?,?)
			ON CONFLICT (agent, room) DO UPDATE SET level = excluded.level`, agent, room, p.Level)
		return err
	})
}

func (s *Store) SetDefaultLevel(ctx context.Context, agent, level string) error {
	if !ValidLevel(level) {
		return errors.New("store: not a level: " + level)
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		stateOf(tx).inboxLabel = agent
		if level == LevelAll {
			if _, err := tx.Exec(`DELETE FROM levels WHERE agent = ? AND room = ''`, agent); err != nil {
				return err
			}
		} else {
			if _, err := tx.Exec(`INSERT INTO levels (agent, room, level) VALUES (?,?,?)
				ON CONFLICT (agent, room) DO UPDATE SET level = excluded.level`, agent, DefaultLevelRoom, level); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`DELETE FROM levels WHERE agent = ? AND room <> '' AND level = ?`, agent, level)
		return err
	})
}

func (s *Store) Levels(ctx context.Context) ([]AgentLevel, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT agent, room, level FROM levels ORDER BY agent, room`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AgentLevel{}
	for rows.Next() {
		var l AgentLevel
		if err := rows.Scan(&l.Agent, &l.Room, &l.Level); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
