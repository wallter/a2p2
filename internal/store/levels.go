package store

import (
	"context"
	"database/sql"
	"errors"
)

// The table levels holds one row per agent, its default (room ”), and one for
// each room where its level differs from that.
const (
	LevelAll       = "all"
	LevelAddressed = "addressed"
	LevelNone      = "none"

	DefaultLevelRoom = ""
)

const PersonLabel = "human"

func ValidLevel(l string) bool { return l == LevelAll || l == LevelAddressed || l == LevelNone }

type AgentLevel struct {
	Agent string `json:"agent"`
	Room  string `json:"room"`
	Level string `json:"level"`
}

// Level is the agent's level in a room: the row of the room, else that of the
// agent's default. The person has neither and reads everything.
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

// SetLevels sets an agent's level in the given rooms, or with nil in every held
// room and as its default for later ones. skip names the messages of a room that
// the change keeps out of the inbox. It returns the rooms held if rooms is nil.
func (s *Store) SetLevels(ctx context.Context, agent string, rooms []string, level string, skip func(rd *Reader, room string) ([]string, error)) (held []LogRoom, err error) {
	if !ValidLevel(level) {
		return nil, errors.New("store: not a level: " + level)
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		rd := &Reader{tx: tx}
		target := rooms
		if rooms == nil {
			var err error
			if held, err = rd.LogRooms(); err != nil {
				return err
			}
			for _, r := range held {
				target = append(target, r.ID)
			}
		}
		stateOf(tx).inboxLabel = agent
		for _, room := range target {
			ids, err := skip(rd, room)
			if err != nil {
				return err
			}
			readingChanged(tx, agent, room) // after what skip read
			for _, id := range ids {
				if _, err := tx.Exec(`INSERT INTO skips (agent, room, msg) VALUES (?,?,?) ON CONFLICT DO NOTHING`, agent, room, id); err != nil {
					return err
				}
			}
		}
		if rooms == nil {
			if _, err := tx.Exec(`DELETE FROM levels WHERE agent = ?`, agent); err != nil {
				return err
			}
			return putLevel(tx, agent, DefaultLevelRoom, level)
		}
		def, err := rd.Level(agent, DefaultLevelRoom)
		if err != nil {
			return err
		}
		for _, room := range rooms {
			if level != def {
				err = putLevel(tx, agent, room, level)
			} else {
				_, err = tx.Exec(`DELETE FROM levels WHERE agent = ? AND room = ?`, agent, room)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return held, nil
}

func putLevel(tx *sql.Tx, agent, room, level string) error {
	_, err := tx.Exec(`INSERT INTO levels (agent, room, level) VALUES (?,?,?)
		ON CONFLICT (agent, room) DO UPDATE SET level = excluded.level`, agent, room, level)
	return err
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
