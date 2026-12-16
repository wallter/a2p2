package store

// Requests waiting for a person: creating, listing, deciding and
// seconding them, and leaving a room.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// CreateRequest stores a new pending request.
func (s *Store) CreateRequest(ctx context.Context, q Request) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := checkGen(tx, q.Room, 0); err != nil {
			return err
		}
		return insertRequest(tx, q)
	})
}

func insertRequest(tx *sql.Tx, q Request) error {
	if q.Seconds == "" {
		if err := checkOwnPending(tx, q.Room, q.Cap); err != nil {
			return err
		}
	}
	_, err := tx.Exec(`INSERT INTO requests (id, kind, action, room, node, name, role, history, seconds, created_at, state, admins, draft, terms)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, q.ID, q.Kind, q.Action, q.Room, q.Node, q.Name, q.Role, q.History, q.Seconds,
		ms(q.Created), RequestPending, q.Admins, q.Draft, q.Terms)
	return err
}

// checkOwnPending fails with ErrTooManyPending while max (if above zero)
// requests this machine started wait in room. Requests raised to second
// another admin's entries have their own budgets (node.raise), so another
// machine's entries never fill this one.
func checkOwnPending(tx *sql.Tx, room string, max int) error {
	if max <= 0 {
		return nil
	}
	var n int
	if err := tx.QueryRow(`SELECT count(*) FROM requests WHERE room = ? AND state = ? AND seconds = ''`, room, RequestPending).Scan(&n); err != nil {
		return err
	}
	if n >= max {
		return ErrTooManyPending
	}
	return nil
}

// Seconding is a request raised to second another admin's entry, without
// the columns raising does not read.
type Seconding struct {
	ID, Seconds, State, Reason string
}

// SecondingRequests lists room's requests raised to second another
// admin's entry, oldest first; with pendingOnly, only those waiting.
func (s *Store) SecondingRequests(ctx context.Context, room string, pendingOnly bool) ([]Seconding, error) {
	q := `SELECT id, seconds, state, reason FROM requests WHERE room = ? AND seconds != ''`
	args := []any{room}
	if pendingOnly {
		q += ` AND state = ?`
		args = append(args, RequestPending)
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY created_at, rowid`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Seconding
	for rows.Next() {
		var x Seconding
		if err := rows.Scan(&x.ID, &x.Seconds, &x.State, &x.Reason); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// Read an invite deadline alongside its pending request using the
// room_invites_request index. Keep the outer table named requests.
const requestCols = `id, kind, action, room, node, name, role, history, seconds, created_at, state, decided_at, entries, reason, admins, not_caught_up, draft, terms, allowance, allowed_by,
	CASE WHEN requests.state = '` + RequestPending + `' AND requests.id != '' THEN
		(SELECT expires_at FROM room_invites WHERE request = requests.id LIMIT 1) END`

func scanRequest(sc interface{ Scan(...any) error }) (Request, error) {
	var q Request
	var created, decided int64
	var deadline sql.NullInt64
	if err := sc.Scan(&q.ID, &q.Kind, &q.Action, &q.Room, &q.Node, &q.Name, &q.Role, &q.History, &q.Seconds,
		&created, &q.State, &decided, &q.Entries, &q.Reason, &q.Admins, &q.NotCaughtUp, &q.Draft, &q.Terms,
		&q.Allowance, &q.AllowedBy, &deadline); err != nil {
		return Request{}, err
	}
	if deadline.Valid {
		q.Deadline = fromMS(deadline.Int64)
	}
	q.Created = fromMS(created)
	if decided != 0 {
		q.DecidedAt = fromMS(decided)
	}
	return q, nil
}

// Requests lists requests, oldest first: of one room if room is set, and
// in one state if state is set.
func (s *Store) Requests(ctx context.Context, room, state string) ([]Request, error) {
	query := `SELECT ` + requestCols + ` FROM requests WHERE 1`
	var args []any
	if room != "" {
		query += " AND room = ?"
		args = append(args, room)
	}
	if state != "" {
		query += " AND state = ?"
		args = append(args, state)
	}
	rows, err := s.db.QueryContext(ctx, query+" ORDER BY created_at, rowid", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Request
	for rows.Next() {
		q, err := scanRequest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// Exclude confirmed sends before loading their drafts. The same mark
// records the sender's confirmation or the person's dismissal.
const unseenSends = `SELECT q.id, q.room, q.state, q.decided_at, q.entries, q.reason, q.draft
		FROM requests q WHERE q.kind=? AND NOT EXISTS
		(SELECT 1 FROM shown s WHERE s.agent=? AND s.room=q.room AND s.key=? || q.id)`

const sendDecisions = unseenSends + `
		AND q.room=? AND q.state<>? AND q.allowed_by=''
		ORDER BY q.created_at, q.rowid`

// UnconfirmedSends visits decisions for the agent in room, oldest first.
// Automatic sends were reported immediately.
// The rows stay open during visit. Do not call UnconfirmedSends
// recursively on the same transaction.
func (rd *Reader) UnconfirmedSends(room, agent string, visit func(Request, SendDraft)) error {
	rows, err := rd.tx.Stmt(stateOf(rd.tx).s.sendDecisions).Query(RequestSendFiles, agent, requestMarkPrefix, room, RequestPending)
	if err != nil {
		return err
	}
	return visitSends(rows, func(q Request, d SendDraft) bool {
		if d.Agent == agent {
			visit(q, d)
		}
		return true
	})
}

// SentAlone visits automatic sends newest first until visit returns false.
func (rd *Reader) SentAlone(person string, visit func(Request, SendDraft) bool) error {
	rows, err := rd.tx.Query(unseenSends+`
		AND q.state=? AND q.allowed_by<>''
		ORDER BY q.created_at DESC, q.rowid DESC`, RequestSendFiles, person, requestMarkPrefix, RequestApproved)
	if err != nil {
		return err
	}
	return visitSends(rows, visit)
}

// visitSends reads only the decision fields and the draft for each send.
func visitSends(rows *sql.Rows, visit func(Request, SendDraft) bool) error {
	defer rows.Close()
	for rows.Next() {
		var q Request
		var decided int64
		var draft sql.RawBytes
		if err := rows.Scan(&q.ID, &q.Room, &q.State, &decided, &q.Entries, &q.Reason, &draft); err != nil {
			return err
		}
		var d SendDraft
		if json.Unmarshal(draft, &d) != nil {
			continue
		}
		q.Kind = RequestSendFiles
		if decided != 0 {
			q.DecidedAt = fromMS(decided)
		}
		if !visit(q, d) {
			break
		}
	}
	return rows.Err()
}

// GetRequest returns one request, or ErrNotFound.
func (s *Store) GetRequest(ctx context.Context, id string) (Request, error) {
	q, err := scanRequest(s.db.QueryRowContext(ctx, `SELECT `+requestCols+` FROM requests WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Request{}, ErrNotFound
	}
	return q, err
}

// DecideRequest records a pending request as declined or failed (with
// reason). Approval is recorded by ApplyLog, with the entry it signed.
func (s *Store) DecideRequest(ctx context.Context, id, state, reason string, now time.Time) error {
	if state != RequestDeclined && state != RequestFailed {
		return errors.New("DecideRequest records only declined or failed")
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE requests SET state = ?, reason = ?, decided_at = ? WHERE id = ? AND state = ?`,
			state, reason, ms(now), id, RequestPending)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrNotFound
		}
		return nil
	})
}

// LeaveRoom is leaving a room locally (DESIGN section 7): the room's
// records, reading state, log, member cache and requests are deleted, and
// the room row stays as a tombstone with the next generation, so a
// response prepared before is refused (ErrStaleGeneration). It returns the
// new generation.
func (s *Store) LeaveRoom(ctx context.Context, room string, now time.Time) (int64, error) {
	var gen int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		g, left, err := roomGen(tx, room)
		if err != nil {
			return err
		}
		if left {
			return ErrLeft
		}
		gen = g + 1
		if err := leaveFiles(tx, room, now); err != nil {
			return err
		}
		dropText(tx, room)
		for _, q := range []string{
			`DELETE FROM records WHERE room = ?`, `DELETE FROM streams WHERE room = ?`,
			`DELETE FROM forks WHERE room = ?`, `DELETE FROM cursors WHERE room = ?`,
			`DELETE FROM reads WHERE room = ?`, `DELETE FROM read_heads WHERE room = ?`,
			`DELETE FROM log WHERE room = ?`, `DELETE FROM room_members WHERE room = ?`,
			`DELETE FROM requests WHERE room = ?`,
			`DELETE FROM observed WHERE room = ?`,
			`DELETE FROM room_invites WHERE room = ?`,
			`DELETE FROM levels WHERE room = ?`, `DELETE FROM skips WHERE room = ?`, `DELETE FROM shown WHERE room = ?`,
			`DELETE FROM relay_marks WHERE room = ?`, // unread since D114; what an older build wrote goes with the room
			`UPDATE joins SET state = '` + JoinLeft + `', reason = 'the room was left here' WHERE room = ? AND state = '` + JoinAccepted + `'`,
		} {
			if _, err := tx.Exec(q, room); err != nil {
				return err
			}
		}
		if err := endAllowances(tx, now, EndedLeft, `kind = 'room' AND room = ?`, room); err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE rooms SET gen = ?, left_at = ? WHERE id = ?`, gen, ms(now), room)
		return err
	})
	// The room's files are queued in this transaction; the caller runs
	// the queue (RunTrash) once it holds no lock other work waits for,
	// and the background timer and every start run it too.
	return gen, err
}
