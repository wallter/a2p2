package store

// What a watch on a thread reads: a few columns of a bounded number of
// records, by index, never a body or a signature (D117).

import (
	"database/sql"
	"errors"
	"time"
)

// Head is the part of a message record a thread watch needs.
type Head struct {
	ID, Author, Agent, Parent, Effect string
	Seq                               int64
	Created                           time.Time
}

// ThreadHeads returns at most limit message records of the thread rooted at
// root (and root itself), created at or after since (zero: any), leaving out
// those written by notAuthor as notAgent when notAuthor is not "", ordered
// as the inbox lists (created, author, position, id), newest first when
// newestFirst. The limit and the filters are in the query, through the
// (room, thread) index.
func (rd *Reader) ThreadHeads(room, root string, since time.Time, notAuthor, notAgent string, newestFirst bool, limit int) ([]Head, error) {
	dir := "ASC"
	if newestFirst {
		dir = "DESC"
	}
	q := `SELECT id, author, agent, parent, effect, seq, created FROM records
		WHERE room = ? AND thread = ? AND +kind = 'message' AND created >= ?`
	args := []any{room, root, ms(since)}
	if since.IsZero() {
		args[2] = int64(0)
	}
	if notAuthor != "" {
		q += ` AND NOT (author = ? AND agent = ?)`
		args = append(args, notAuthor, notAgent)
	}
	q += ` ORDER BY created ` + dir + `, author ` + dir + `, seq ` + dir + `, id ` + dir + ` LIMIT ?`
	args = append(args, limit)
	rows, err := rd.tx.Query(q, args...)
	rd.read++
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Head
	for rows.Next() {
		var h Head
		var created int64
		if err := rows.Scan(&h.ID, &h.Author, &h.Agent, &h.Parent, &h.Effect, &h.Seq, &created); err != nil {
			return nil, err
		}
		h.Created = fromMS(created)
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// The root is not named by its own thread.
	var r Head
	var created int64
	err = rd.tx.QueryRow(`SELECT id, author, agent, parent, effect, seq, created FROM records
		WHERE room = ? AND id = ? AND +kind = 'message' AND thread = '' AND created >= ?`, room, root, args[2]).
		Scan(&r.ID, &r.Author, &r.Agent, &r.Parent, &r.Effect, &r.Seq, &created)
	if err == nil && !(notAuthor != "" && r.Author == notAuthor && r.Agent == notAgent) {
		r.Created = fromMS(created)
		out = append(out, r)
		less := func(a, b Head) bool {
			switch {
			case !a.Created.Equal(b.Created):
				return a.Created.Before(b.Created)
			case a.Author != b.Author:
				return a.Author < b.Author
			case a.Seq != b.Seq:
				return a.Seq < b.Seq
			}
			return a.ID < b.ID
		}
		for i := len(out) - 1; i > 0; i-- { // insertion of the last element
			if newestFirst && less(out[i-1], out[i]) || !newestFirst && less(out[i], out[i-1]) {
				out[i-1], out[i] = out[i], out[i-1]
			} else {
				break
			}
		}
		if len(out) > limit {
			out = out[:limit]
		}
	}
	return out, nil
}

// ParentOf is the parent of message id in room, and whether it is held.
func (rd *Reader) ParentOf(room, id string) (string, bool, error) {
	var p string
	err := rd.tx.QueryRow(`SELECT parent FROM records WHERE room = ? AND id = ?`, room, id).Scan(&p)
	rd.read++
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", false, nil
		}
		return "", false, err
	}
	return p, true, nil
}
