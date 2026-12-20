package store

import (
	"database/sql"
	"strings"
)

const PersonLabel = "human"

func addressNewRoom(tx *sql.Tx, room string) error {
	if _, err := tx.Exec(`INSERT OR IGNORE INTO levels (agent, room, level)
		SELECT agent, ?, ? FROM registrations
		WHERE lower(agent) <> ? AND agent NOT IN (SELECT agent FROM levels WHERE room = ?)`,
		room, LevelAddressed, strings.ToLower(PersonLabel), DefaultLevelRoom); err != nil {
		return err
	}
	return hook(tx, "room:levels")
}
