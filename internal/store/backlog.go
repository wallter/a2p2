package store

import (
	"database/sql"
	"errors"
	"time"
)

// What was here when the rule of D201 came: agents and joins up to these row
// ids keep the unread mail they had. Rows of both tables are never deleted or
// renumbered, so a later one always has a higher row id, whatever the clock.
const (
	metaOldAgents = "backlog_agents"
	metaOldJoins  = "backlog_joins"
)

// markOldReaders notes, once per database, which agents and joins are older
// than the rule of ReadsSince.
func (s *Store) markOldReaders() error {
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM meta WHERE key IN (?,?)`, metaOldAgents, metaOldJoins).Scan(&n); err != nil || n == 2 {
		return err
	}
	_, err := s.db.Exec(`INSERT OR IGNORE INTO meta (key, value)
		SELECT ?, coalesce(max(rowid), 0) FROM agents UNION ALL SELECT ?, coalesce(max(rowid), 0) FROM joins`,
		metaOldAgents, metaOldJoins)
	return err
}

const readsSince = `SELECT max(
 coalesce((SELECT first_seen_at FROM agents WHERE id = ? AND rowid > (SELECT value FROM meta WHERE key = '` + metaOldAgents + `')), 0),
 coalesce((SELECT max(j.created_at) FROM joins j JOIN rooms r ON r.id = j.room
  WHERE j.room = ? AND j.pinned_gen = r.gen AND j.rowid > (SELECT value FROM meta WHERE key = '` + metaOldJoins + `')), 0))`

// ReadsSince is when the agent with this ID could first read the room: its
// first registration, or the moment this machine accepted the invite to the
// room it holds now, whichever is later. It is zero for one that is older than
// the rule.
func (rd *Reader) ReadsSince(id, room string) (time.Time, error) {
	var at sql.NullInt64
	err := rd.tx.QueryRow(readsSince, id, room).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) || err == nil && at.Int64 == 0 {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	return fromMS(at.Int64), nil
}
