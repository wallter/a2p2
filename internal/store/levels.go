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
	_, err := s.SetLevels(ctx, agent, []string{room}, false, "", func(rd *Reader, _ string) (LevelPlan, error) {
		return plan(rd)
	})
	return err
}

func (s *Store) SetLevels(ctx context.Context, agent string, rooms []string, setDefault bool, defaultLevel string, plan func(*Reader, string) (LevelPlan, error)) ([]LogRoom, error) {
	if setDefault && !ValidLevel(defaultLevel) {
		return nil, errors.New("store: not a level: " + defaultLevel)
	}
	var committed []LogRoom
	err := s.tx(ctx, func(tx *sql.Tx) error {
		rd := &Reader{tx: tx}
		target := rooms
		if setDefault {
			var err error
			committed, err = rd.LogRooms()
			if err != nil {
				return err
			}
			target = make([]string, len(committed))
			for i, r := range committed {
				target[i] = r.ID
			}
		}
		plans := make([]LevelPlan, len(target))
		for i, room := range target {
			if plan == nil {
				plans[i] = LevelPlan{Level: defaultLevel}
				continue
			}
			p, err := plan(rd, room)
			if err != nil {
				return err
			}
			if !ValidLevel(p.Level) {
				return errors.New("store: not a level: " + p.Level)
			}
			plans[i] = p
		}
		stateOf(tx).inboxLabel = agent
		var def string
		if setDefault {
			def = defaultLevel
			if defaultLevel == LevelAll {
				if _, err := tx.Exec(`DELETE FROM levels WHERE agent = ? AND room = ''`, agent); err != nil {
					return err
				}
			} else {
				if _, err := tx.Exec(`INSERT INTO levels (agent, room, level) VALUES (?,?,?)
					ON CONFLICT (agent, room) DO UPDATE SET level = excluded.level`, agent, DefaultLevelRoom, defaultLevel); err != nil {
					return err
				}
			}
			if _, err := tx.Exec(`DELETE FROM levels WHERE agent = ? AND room <> '' AND level = ?`, agent, defaultLevel); err != nil {
				return err
			}
		} else {
			err := tx.QueryRow(`SELECT level FROM levels WHERE agent = ? AND room = ''`, agent).Scan(&def)
			if errors.Is(err, sql.ErrNoRows) {
				def = LevelAll
				err = nil
			}
			if err != nil {
				return err
			}
		}
		for i, room := range target {
			p := plans[i]
			for _, m := range p.Skip {
				if _, err := tx.Exec(`INSERT INTO skips (agent, room, msg) VALUES (?,?,?) ON CONFLICT DO NOTHING`,
					agent, room, m); err != nil {
					return err
				}
			}
			if p.Level == def {
				if _, err := tx.Exec(`DELETE FROM levels WHERE agent = ? AND room = ?`, agent, room); err != nil {
					return err
				}
				continue
			}
			if _, err := tx.Exec(`INSERT INTO levels (agent, room, level) VALUES (?,?,?)
				ON CONFLICT (agent, room) DO UPDATE SET level = excluded.level`, agent, room, p.Level); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return committed, nil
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
