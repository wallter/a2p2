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

type Shown struct {
	Key     string
	Version string
	Msg     string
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
			res, err := writeReadingBatch(tx, putShown, agent, room, rows[:n])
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
		return nil
	})
	return changed && err == nil, err
}

const (
	readingBatch   = 128
	readingColumns = " (agent, room, key, version, msg) VALUES (?1,?2,?,?,?)"
	putShown       = "INSERT INTO shown" + readingColumns
	putReads       = "INSERT INTO reads" + readingColumns
	updateReading  = `
		ON CONFLICT (agent, room, key) DO UPDATE SET version = excluded.version, msg = excluded.msg
		WHERE version <> excluded.version OR msg <> excluded.msg`
)

func writeReadingBatch[T Shown | Read](tx *sql.Tx, insert, agent, room string, batch []T) (sql.Result, error) {
	if len(batch) == 1 {
		r := Read(batch[0])
		return tx.Exec(insert+updateReading, agent, room, r.Key, r.Version, r.Msg)
	}
	args := make([]any, 2, 2+len(batch)*3)
	args[0], args[1] = agent, room
	for _, item := range batch {
		r := Read(item)
		args = append(args, r.Key, r.Version, r.Msg)
	}
	return tx.Exec(insert+strings.Repeat(",(?1,?2,?,?,?)", len(batch)-1)+updateReading, args...)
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

func (rd *Reader) ShownText(agent, room, msg string) (bool, error) {
	var n int
	err := rd.tx.QueryRow(`SELECT count(*) FROM shown WHERE agent = ? AND room = ? AND msg = ? AND version <> ''`,
		agent, room, msg).Scan(&n)
	return n > 0, err
}
