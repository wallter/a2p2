package store

// What a read showed an agent, and the order readers see (D-reading).
// This is migration 12.
//
// History pages by (created, author, seq, id), the order of every view of
// messages (node.sortEntries): an author's own messages of one millisecond
// come in the order written, and others' by author, the same on every
// machine. records_reading replaces records_history's (created, id).
//
// shown holds three kinds of local reading state:
//
//   - A receipt: a full inbox listing showed the agent the entry with this
//     key, at this version. Seen confirms only an entry with a receipt, and
//     a message with one is never kept out of the inbox by a level changed
//     since. Confirming the entry deletes its receipt: the read replaces it.
//   - A text mark: key "s:" + msg, written when a thread, branch, recent or
//     skipped view showed the agent the message's text.
//   - A request mark: the agent confirmed the result of a file send, or
//     the person dismissed a send made without asking. It has no version.
//
// A receipt or text mark with a non-empty version lets the agent report the message
// handled. Neither moves a cursor or marks anything seen. The reads table
// could not carry them: a row there is a confirmation, and its versions
// decide which replace and withdraw notices an agent gets.

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// TextMarkKey is the key of the text mark of message msg.
func TextMarkKey(msg string) string { return textMarkPrefix + msg }

const textMarkPrefix = "s:"

const requestMarkPrefix = "q:"

// RequestMarkKey identifies a confirmed file request, separate from messages.
func RequestMarkKey(id string) string { return requestMarkPrefix + id }

// Shown is one row of what a read showed an agent: a receipt (Key is the
// entry's key), a text mark or a request mark.
type Shown struct {
	Key     string
	Version string
	Msg     string
}

// Show records rows for agent in room, in one transaction: ShowAt with
// no generation, so only a room no longer held is refused.
func (s *Store) Show(ctx context.Context, agent, room string, rows []Shown) error {
	_, err := s.ShowAt(ctx, agent, room, 0, rows)
	return err
}

// ShowAt records rows for agent in room, in one transaction. A row for a
// key already recorded takes the new version. The read that showed them
// was an earlier transaction, at generation gen of room (RoomGen; 0: not
// known): if room is no longer held, or was left and joined again since
// (another generation), nothing is recorded, so no receipt outlives the
// leave into a rejoin (F70).
// It reports whether an inbox receipt changed. A text mark lets an
// agent handle a message or fetch files but never changes its inbox.
func (s *Store) ShowAt(ctx context.Context, agent, room string, gen int64, rows []Shown) (bool, error) {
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
		// Separate text marks from receipts so RowsAffected can tell
		// whether any inbox state changed, even for a mixed page.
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

// Bind agent and room once, plus three parameters per row. Even a
// large page stays below SQLite's original 999-variable limit.
const (
	readingBatch   = 128
	readingColumns = " (agent, room, key, version, msg) VALUES (?1,?2,?,?,?)"
	putShown       = "INSERT INTO shown" + readingColumns
	putReads       = "INSERT INTO reads" + readingColumns
	updateReading  = `
		ON CONFLICT (agent, room, key) DO UPDATE SET version = excluded.version, msg = excluded.msg
		WHERE version <> excluded.version OR msg <> excluded.msg`
)

// writeReadingBatch preserves input order for repeated keys in a page.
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

// RoomGen returns room's generation, or 0 when room is not held (never
// joined, or left).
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

// Receipts returns agent's receipts in room: entry key -> version listed.
// Text and request marks are separate from listing receipts.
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

// ShownText reports whether a read showed agent the text of message msg
// in room: a receipt or text mark with a version.
func (rd *Reader) ShownText(agent, room, msg string) (bool, error) {
	var n int
	err := rd.tx.QueryRow(`SELECT count(*) FROM shown WHERE agent = ? AND room = ? AND msg = ? AND version <> ''`,
		agent, room, msg).Scan(&n)
	return n > 0, err
}
