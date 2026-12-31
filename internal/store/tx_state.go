// What a write transaction collects while it runs, such as the records that lost
// their text, to use when it commits.

package store

import (
	"database/sql"
	"sync"
)

type textNote struct {
	room, author, epoch, id, reason string
	seq, created                    int64
}

type txState struct {
	inboxLabel     string
	inboxUnchanged bool
	view           *string // changesOnly
	nothing        bool    // no row changed, so nobody is told
	s              *Store
	write          bool
	notes          []textNote
	lostGrants     []Grant // log only after commit
	dates          dateChanges
	drop           map[string]bool
	deferHeads     bool
	seenBy         string // SeenWithWrite
	seen           SeenPlan
	seenAt         int64 // the newest record when it was planned
}

var txStates sync.Map

func stateOf(tx *sql.Tx) *txState {
	if v, ok := txStates.Load(tx); ok {
		return v.(*txState)
	}
	return nil
}

func noteText(tx *sql.Tx, n textNote) {
	if ts := stateOf(tx); ts != nil && ts.write {
		ts.notes = append(ts.notes, n)
	}
}

func dropText(tx *sql.Tx, room string) {
	if ts := stateOf(tx); ts != nil && ts.write {
		if ts.drop == nil {
			ts.drop = map[string]bool{}
		}
		ts.drop[room] = true
	}
}

const returningNoted = `RETURNING room, author, epoch, id, reason, seq, created`

func queryNoted(tx *sql.Tx, q string, args ...any) (int64, error) {
	rows, err := tx.Query(q, args...)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var c int64
	for rows.Next() {
		var n textNote
		if err := rows.Scan(&n.room, &n.author, &n.epoch, &n.id, &n.reason, &n.seq, &n.created); err != nil {
			return c, err
		}
		noteText(tx, n)
		c++
	}
	return c, rows.Err()
}

func execNoted(tx *sql.Tx, q string, args ...any) error {
	_, err := queryNoted(tx, q, args...)
	return err
}
