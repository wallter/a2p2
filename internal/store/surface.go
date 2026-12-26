// Queries for what people and agents are shown: history, decisions, who wrote,
// and the newest message of each room.

package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// RoomActivity uses one records_reading index lookup per held room.
func (s *Store) RoomActivity(ctx context.Context) (map[string]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, COALESCE(
   (SELECT MAX(created) FROM records WHERE room = rooms.id AND kind = 'message'), 0)
   FROM rooms WHERE left_at = 0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	activity := make(map[string]int64)
	for rows.Next() {
		var id string
		var created int64
		if err := rows.Scan(&id, &created); err != nil {
			return nil, err
		}
		activity[id] = created
	}
	return activity, rows.Err()
}

const RequestNetwork = "network"

// RequestDoor is the kind of the decision whether the door for a phone is open.
const RequestDoor = "door"

func (s *Store) RecordDecision(ctx context.Context, q Request) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := insertDecision(tx, q); err != nil {
			return err
		}
		if q.Kind == RequestNetwork && q.Action == networkOff {

			return endAllowances(tx, q.DecidedAt, EndedNetOff, `1`)
		}
		return nil
	})
}

const networkOff = "off"

func insertDecision(tx *sql.Tx, q Request) error {
	_, err := tx.Exec(`INSERT INTO requests (id, kind, action, room, node, name, role, history, seconds, created_at,
		state, decided_at, admins, draft, allowance, allowed_by) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, q.ID, q.Kind, q.Action,
		q.Room, q.Node, q.Name, q.Role, q.History, q.Seconds, ms(q.Created), RequestApproved, ms(q.DecidedAt), q.Admins, q.Draft,
		q.Allowance, q.AllowedBy)
	return err
}

func (s *Store) LatestDecision(ctx context.Context, kind string) (Request, bool, error) {
	q, err := scanRequest(s.db.QueryRowContext(ctx, `SELECT `+requestCols+` FROM requests
		WHERE kind = ? AND state = ? ORDER BY rowid DESC LIMIT 1`, kind, RequestApproved))
	if errors.Is(err, sql.ErrNoRows) {
		return Request{}, false, nil
	}
	return q, err == nil, err
}

type Place struct {
	Created time.Time
	Author  string
	Seq     int64
	ID      string
}

func PlaceOf(r *core.Record) Place {
	f := r.Fields()
	return Place{Created: f.Created, Author: r.Author(), Seq: f.Seq, ID: r.ID()}
}

const (
	historyWhere  = `WHERE room = ? AND kind = 'message' AND reason = ? `
	historySelect = messageSelect + historyWhere
	historyOrder  = `ORDER BY created DESC, author DESC, seq DESC, id DESC LIMIT ?`
	historyStart  = historySelect + historyOrder
	historyPast   = `AND (created, author, seq, id) < (?, ?, ?, ?) `
	historyBefore = historySelect + historyPast + historyOrder
)

const earlierPlaces = `SELECT created, author, seq, id,
	EXISTS (SELECT 1 FROM records AS t WHERE t.room = records.room AND t.ref = records.id)
	FROM records ` + historyWhere + `AND created < ? ` + historyOrder

func (rd *Reader) EarlierPlaces(room string, before time.Time, limit int, visit func(Place) bool) (resume bool, err error) {
	if limit <= 0 {
		return false, nil
	}
	rows, err := rd.tx.Query(earlierPlaces, room, ReasonLive, ms(before), limit)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	var p Place
	var created int64
	var referenced bool
	for rows.Next() {
		if err := rows.Scan(&created, &p.Author, &p.Seq, &p.ID, &referenced); err != nil {
			return false, err
		}
		if referenced {
			return true, nil
		}
		p.Created = fromMS(created)
		if !visit(p) {
			return false, nil
		}
		limit--
	}
	return limit == 0, rows.Err()
}

func (rd *Reader) ReadHistory(room string, p Place, limit int, visit func(ReadRecord, bool)) error {
	query, args := historyArgs(room, p, limit, historyStart, historyBefore)
	return rd.readMessages(visit, query, args...)
}

func historyArgs(room string, p Place, limit int, start, before string) (string, []any) {
	if p.Created.IsZero() {
		return start, []any{room, ReasonLive, limit}
	}
	return before, []any{room, ReasonLive, ms(p.Created), p.Author, p.Seq, p.ID, limit}
}

type MissingRecord struct {
	Room    string
	ID      string
	Created time.Time
}

const sqlMissingBetween = `SELECT room, id, created FROM records
	WHERE ` + expiryCandidates + ` AND reason = 'missing' AND created >= ? AND created < ? AND (created, id) > (?, ?)
	ORDER BY created, id LIMIT ?`

func (s *Store) MissingBetween(ctx context.Context, from, to time.Time, after MissingRecord, limit int) ([]MissingRecord, error) {
	lo, id := ms(from), ""
	if !after.Created.IsZero() {
		lo, id = ms(after.Created), after.ID
	}

	rows, err := s.db.QueryContext(ctx, sqlMissingBetween, max(ms(from), lo), ms(to), lo, id, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MissingRecord
	for rows.Next() {
		var m MissingRecord
		var c int64
		if err := rows.Scan(&m.Room, &m.ID, &c); err != nil {
			return nil, err
		}
		m.Created = fromMS(c)
		out = append(out, m)
	}
	return out, rows.Err()
}

type Writer struct {
	Node  string
	Agent string
	Last  time.Time
}

// Who wrote in a room, all from the index records_writers alone.
const (
	labelWriters = `SELECT DISTINCT author FROM records WHERE room = ? AND kind = 'message' AND agent = ? ORDER BY author`
	lastWrote    = `SELECT created FROM records WHERE room = ? AND kind = 'message' AND author = ? AND agent = ?
		ORDER BY created DESC LIMIT 1`
	wroteSince = `SELECT EXISTS (SELECT 1 FROM records
		WHERE room = ? AND kind = 'message' AND created >= ? AND author = ? AND agent = ?)`
	unanswered = `SELECT m.id FROM records m WHERE m.room = ?1 AND m.kind = 'message' AND m.created BETWEEN ?2 AND ?3
		AND m.author = ?4 AND m.agent = ?5
		AND NOT EXISTS (SELECT 1 FROM records r WHERE r.room = ?1 AND r.parent = m.id AND r.kind = 'message' AND r.effect = 'ok'
			AND (r.author <> ?4 OR r.agent <> ?5))
		AND NOT EXISTS (SELECT 1 FROM records h WHERE h.room = ?1 AND h.ref = m.id AND h.kind IN ('handled', 'withdraw') AND h.effect = 'ok')
		ORDER BY m.created DESC`
	roomWriters = `SELECT author, agent, MAX(created) AS last FROM records
		WHERE room = ? AND kind = 'message' GROUP BY author, agent ORDER BY last DESC, author, agent`
)

func (rd *Reader) WroteAs(room, label string) ([]string, error) {
	rows, err := rd.tx.Query(labelWriters, room, label)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// LastWrote is when the newest message here of an agent in the room was
// written, or zero.
func (rd *Reader) LastWrote(room, node, label string) (time.Time, error) {
	var at int64
	err := rd.tx.QueryRow(lastWrote, room, node, label).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	return fromMS(at), err
}

// Unanswered lists the messages an agent wrote in a room between two times
// that nobody else replied to, reported handled, or that were withdrawn, newest
// first.
func (rd *Reader) Unanswered(room, node, label string, from, to time.Time) (ids []string, err error) {
	rows, err := rd.tx.Query(unanswered, room, ms(from), ms(to), node, label)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// WroteSince reports whether an agent posted in a room since then.
func (rd *Reader) WroteSince(room, node, label string, since time.Time) (bool, error) {
	var found bool
	err := rd.tx.QueryRow(wroteSince, room, ms(since), node, label).Scan(&found)
	return found, err
}

func (rd *Reader) Writers(room string, nodes []string, limit int) ([]Writer, error) {
	if len(nodes) == 0 || limit <= 0 {
		return nil, nil
	}
	keep := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		keep[n] = true
	}
	rows, err := rd.tx.Query(roomWriters, room)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Writer
	for rows.Next() {
		var w Writer
		var at int64
		if err := rows.Scan(&w.Node, &w.Agent, &at); err != nil {
			return nil, err
		}
		w.Last = fromMS(at)
		if !keep[w.Node] {
			continue
		}
		if out = append(out, w); len(out) == limit {
			break
		}
	}
	return out, rows.Err()
}
