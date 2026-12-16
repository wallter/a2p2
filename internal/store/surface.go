package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// RequestNetwork is the kind of a person's decision on networking: Action
// is the state chosen (off, outbound or on) and Name the address listened
// on when on; Role holds its words. Such a request belongs to no room and
// is recorded decided.
const RequestNetwork = "network"

// RecordDecision stores q as already decided (approved at q.DecidedAt): a
// person's decision that signs nothing, such as turning networking on.
// Turning networking off ends every open permission (D98) with it.
func (s *Store) RecordDecision(ctx context.Context, q Request) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := insertDecision(tx, q); err != nil {
			return err
		}
		if q.Kind == RequestNetwork && q.Action == networkOff {
			// The person turned networking off: what was allowed in advance
			// must not turn it on again (D98).
			return endAllowances(tx, q.DecidedAt, EndedNetOff, `1`)
		}
		return nil
	})
}

// networkOff is the action of a networking decision that turns it off
// (node.NetworkOff).
const networkOff = "off"

func insertDecision(tx *sql.Tx, q Request) error {
	_, err := tx.Exec(`INSERT INTO requests (id, kind, action, room, node, name, role, history, seconds, created_at,
		state, decided_at, admins, draft, allowance, allowed_by) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, q.ID, q.Kind, q.Action,
		q.Room, q.Node, q.Name, q.Role, q.History, q.Seconds, ms(q.Created), RequestApproved, ms(q.DecidedAt), q.Admins, q.Draft,
		q.Allowance, q.AllowedBy)
	return err
}

// LatestDecision is the approved request of kind recorded last, if any:
// by the order the writes committed (SQLite's rowid, which grows with each
// insert and which nothing here renumbers: no VACUUM), not by a clock that
// can go back or an id.
func (s *Store) LatestDecision(ctx context.Context, kind string) (Request, bool, error) {
	q, err := scanRequest(s.db.QueryRowContext(ctx, `SELECT `+requestCols+` FROM requests
		WHERE kind = ? AND state = ? ORDER BY rowid DESC LIMIT 1`, kind, RequestApproved))
	if errors.Is(err, sql.ErrNoRows) {
		return Request{}, false, nil
	}
	return q, err == nil, err
}

// RecentDecisions are the approved requests of kind recorded last, the
// latest first, at most n: in the order LatestDecision uses.
func (s *Store) RecentDecisions(ctx context.Context, kind string, n int) ([]Request, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+requestCols+` FROM requests
		WHERE kind = ? AND state = ? ORDER BY rowid DESC LIMIT ?`, kind, RequestApproved, n)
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

// Place is where a message sits in the order readers see: (created,
// author, seq, id), every field signed (shown.go). Created is the author's
// clock, so an author can place a message before a reply written after it,
// or date it so early that its text expires soon after it arrives (F31,
// deferred: DECISIONS D62).
type Place struct {
	Created time.Time
	Author  string
	Seq     int64
	ID      string
}

// PlaceOf is r's place.
func PlaceOf(r *core.Record) Place {
	f := r.Fields()
	return Place{Created: f.Created, Author: r.Author(), Seq: f.Seq, ID: r.ID()}
}

const (
	historyWhere  = `WHERE room = ? AND kind = 'message' AND reason = ? `
	historySelect = messageSelect + historyWhere
	historyOrder  = `ORDER BY created DESC, author DESC, seq DESC, id DESC LIMIT ?`
	historyStart  = historySelect + historyOrder
	historyBefore = historySelect + `AND (created, author, seq, id) < (?, ?, ?, ?) ` + historyOrder
)

const earlierPlaces = `SELECT created, author, seq, id,
	EXISTS (SELECT 1 FROM records AS t WHERE t.room = records.room AND t.ref = records.id)
	FROM records ` + historyWhere + `AND created < ? ` + historyOrder

// EarlierPlaces visits live message positions before a registration boundary,
// newest first. A false visit stops the scan. On a full page or before
// the first referenced message, resume is true. Continue with ReadHistory
// at the last visited place, or Place{Created: before} if none was visited.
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

// ReadHistory visits up to limit messages with text, newest first,
// strictly before p (zero starts at the newest). As in ReadThread,
// referenced includes every ref in this room, regardless of effect.
func (rd *Reader) ReadHistory(room string, p Place, limit int, visit func(ReadRecord, bool)) error {
	if p.Created.IsZero() {
		return rd.readMessages(visit, historyStart, room, ReasonLive, limit)
	}
	return rd.readMessages(visit, historyBefore, room, ReasonLive, ms(p.Created), p.Author, p.Seq, p.ID, limit)
}

// MissingRecord is a record whose text has been missing here since before
// some time.
type MissingRecord struct {
	Room    string
	ID      string
	Created time.Time
}

const sqlMissingBetween = `SELECT room, id, created FROM records
	WHERE ` + expiryCandidates + ` AND reason = 'missing' AND created >= ? AND created < ? AND (created, id) > (?, ?)
	ORDER BY created, id LIMIT ?`

// MissingBetween lists up to limit records whose text is missing here and
// that were written at or after from and before to, oldest first by
// (created, id), strictly after the record after (zero: from the start).
// from is how a caller leaves out text past retention by its clock before
// a prune has marked it expired.
func (s *Store) MissingBetween(ctx context.Context, from, to time.Time, after MissingRecord, limit int) ([]MissingRecord, error) {
	lo, id := ms(from), ""
	if !after.Created.IsZero() {
		lo, id = ms(after.Created), after.ID
	}
	// Seek from the later of the retention boundary and this page's
	// cursor. The ID breaks ties within the cursor's millisecond.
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

// Writer is an agent seen writing messages in a room: its machine, its
// label, and when it last wrote (by the record's signed creation time).
type Writer struct {
	Node  string
	Agent string
	Last  time.Time
}

// WroteAs lists the machines that wrote a message in room as agent label,
// from the records held here.
func (rd *Reader) WroteAs(room, label string) ([]string, error) {
	rows, err := rd.tx.Query(`SELECT DISTINCT author FROM records
		WHERE room = ? AND kind = 'message' AND agent = ? ORDER BY author`, room, label)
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

// Writers lists, newest first, up to limit agents of the machines in nodes
// that wrote a message in room, from the records held here (any text
// state). The limit applies after the machines are chosen, so writers of
// machines no longer in nodes cannot fill it; the rows are one per writer,
// read until limit are kept. It reads headers only, never text.
func (rd *Reader) Writers(room string, nodes []string, limit int) ([]Writer, error) {
	if len(nodes) == 0 || limit <= 0 {
		return nil, nil
	}
	keep := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		keep[n] = true
	}
	rows, err := rd.tx.Query(`SELECT author, agent, MAX(created) AS last FROM records
		WHERE room = ? AND kind = 'message' GROUP BY author, agent ORDER BY last DESC, author, agent`, room)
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
