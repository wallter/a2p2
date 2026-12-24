package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

func TextMarkKey(msg string) string { return textMarkPrefix + msg }

const textMarkPrefix = "s:"

const requestMarkPrefix = "q:"

func RequestMarkKey(id string) string { return requestMarkPrefix + id }

// How a message was shown to the agent.
const (
	ShownListed  = 0
	ShownPrinted = 1 // whole, by a wait: the agent's next wait marks it seen
	ShownCut     = 2 // only the start of its text: unread until a read gives it whole
	ShownRest    = 3 // cut, and given whole since: read once the reader reports that
)

type Shown struct {
	Key     string
	Version string
	Msg     string
	How     int
}

// Receipt is the version of a message that a read showed, and how.
type Receipt struct {
	Version string
	How     int
}

func (s *Store) Show(ctx context.Context, agent, room string, rows []Shown) error {
	_, err := s.ShowAt(ctx, agent, room, 0, rows, nil)
	return err
}

// ShowAt records what a read of generation gen showed the agent, or of that what
// current returns, which runs in the same transaction.
func (s *Store) ShowAt(ctx context.Context, agent, room string, gen int64, rows []Shown, current func(*Reader, []Shown) ([]Shown, error)) (bool, error) {
	if len(rows) == 0 {
		return false, nil
	}
	changed := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		switch err := checkGen(tx, room, gen); {
		case errors.Is(err, ErrLeft), errors.Is(err, ErrNotFound), errors.Is(err, ErrStaleGeneration):
			stateOf(tx).inboxUnchanged = true
			return nil
		case err != nil:
			return err
		}
		if current != nil {
			var err error
			if rows, err = current(&Reader{tx: tx}, rows); err != nil {
				return err
			}
		}

		for len(rows) > 0 {
			mark := strings.HasPrefix(rows[0].Key, textMarkPrefix)
			n := 1
			for n < min(len(rows), readingBatch) && strings.HasPrefix(rows[n].Key, textMarkPrefix) == mark {
				n++
			}
			res, err := writeShown(tx, agent, room, rows[:n])
			if err != nil {
				return err
			}
			if !mark && !changed {
				count, err := res.RowsAffected()
				if err != nil {
					return err
				}
				changed = count > 0
			}
			rows = rows[n:]
		}
		stateOf(tx).inboxLabel = agent
		stateOf(tx).inboxUnchanged = !changed
		if changed {
			readingChanged(tx, agent, room)
		}
		return nil
	})
	return changed && err == nil, err
}

const (
	readingBatch   = 128
	readingColumns = " (agent, room, key, version, msg) VALUES (?1,?2,?,?,?)"
	putReads       = "INSERT INTO reads" + readingColumns
	updateReading  = `
		ON CONFLICT (agent, room, key) DO UPDATE SET version = excluded.version, msg = excluded.msg
		WHERE version <> excluded.version OR msg <> excluded.msg`
)

func writeReads(tx *sql.Tx, agent, room string, batch []Read) (sql.Result, error) {
	args := make([]any, 2, 2+len(batch)*3)
	args[0], args[1] = agent, room
	for _, r := range batch {
		args = append(args, r.Key, r.Version, r.Msg)
	}
	return tx.Exec(putReads+strings.Repeat(",(?1,?2,?,?,?)", len(batch)-1)+updateReading, args...)
}

// writeShown records rows. A new version starts as it was shown now; the same
// version keeps what is already known of it, but for ShownCut and ShownRest.
func writeShown(tx *sql.Tx, agent, room string, batch []Shown) (sql.Result, error) {
	args := make([]any, 4, 4+len(batch)*4)
	args[0], args[1], args[2], args[3] = agent, room, ShownCut, ShownRest
	for _, r := range batch {
		args = append(args, r.Key, r.Version, r.Msg, r.How)
	}
	return tx.Exec("INSERT INTO shown (agent, room, key, version, msg, how) VALUES (?1,?2,?5,?6,?7,?8)"+
		strings.Repeat(",(?1,?2,?,?,?,?)", len(batch)-1)+`
		ON CONFLICT (agent, room, key) DO UPDATE SET version = excluded.version, msg = excluded.msg,
			how = CASE WHEN version = excluded.version AND how = ?3 AND excluded.how < ?3 THEN ?4 ELSE excluded.how END
		WHERE version <> excluded.version OR msg <> excluded.msg OR excluded.how > how OR how = ?3 AND excluded.how <> ?3`, args...)
}

// ChangeShown says that these versions, shown as from says, now count as to.
func (s *Store) ChangeShown(ctx context.Context, agent string, reads []Read, from, to int) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		stateOf(tx).inboxUnchanged = true
		for _, r := range reads {
			var room string // a key names a record, which is of one room
			err := tx.QueryRow(`UPDATE shown SET how = ? WHERE agent = ? AND key = ? AND version = ? AND how = ? RETURNING room`,
				to, agent, r.Key, r.Version, from).Scan(&room)
			switch {
			case errors.Is(err, sql.ErrNoRows):
			case err != nil:
				return err
			default:
				readingChanged(tx, agent, room)
			}
		}
		return nil
	})
}

// CutShown lists the receipts of the agent in a room whose text a read has cut:
// ShownCut and ShownRest.
func (rd *Reader) CutShown(agent, room string) ([]Shown, error) {
	rows, err := rd.tx.Query(`SELECT key, version, msg, how FROM shown WHERE agent = ? AND room = ? AND how >= ?`, agent, room, ShownCut)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Shown
	for rows.Next() {
		var r Shown
		if err := rows.Scan(&r.Key, &r.Version, &r.Msg, &r.How); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func deleteReceipts(tx *sql.Tx, agent, room string, batch []Read) error {
	const prefix = "DELETE FROM shown WHERE agent = ? AND room = ? AND key"
	if len(batch) == 1 {
		_, err := tx.Exec(prefix+" = ?", agent, room, batch[0].Key)
		return err
	}
	keys := make([]any, 2, 2+len(batch))
	keys[0], keys[1] = agent, room
	for _, r := range batch {
		keys = append(keys, r.Key)
	}
	_, err := tx.Exec(prefix+" IN (?"+strings.Repeat(",?", len(batch)-1)+")", keys...)
	return err
}

func (rd *Reader) RoomGen(room string) (int64, error) {
	gen, left, err := roomGen(rd.tx, room)
	switch {
	case errors.Is(err, ErrNotFound):
		return 0, nil
	case err != nil:
		return 0, err
	case left:
		return 0, nil
	}
	return gen, nil
}

func (rd *Reader) Receipts(agent, room string) (map[string]string, error) {
	rows, err := rd.tx.Query(`SELECT key, version FROM shown WHERE agent = ? AND room = ? AND key NOT LIKE 's:%' AND key NOT LIKE ?`,
		agent, room, requestMarkPrefix+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// HowShown lists the agent's receipts in a room and how each was shown.
func (rd *Reader) HowShown(agent, room string) (map[string]Receipt, error) {
	rows, err := rd.tx.Query(`SELECT key, version, how FROM shown WHERE agent = ? AND room = ? AND key NOT LIKE 's:%'`, agent, room)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Receipt{}
	for rows.Next() {
		var k string
		var r Receipt
		if err := rows.Scan(&k, &r.Version, &r.How); err != nil {
			return nil, err
		}
		out[k] = r
	}
	return out, rows.Err()
}

func (rd *Reader) ShownText(agent, room, msg string) (bool, error) {
	var n int
	err := rd.tx.QueryRow(`SELECT count(*) FROM shown WHERE agent = ? AND room = ? AND msg = ? AND version <> ''`,
		agent, room, msg).Scan(&n)
	return n > 0, err
}
