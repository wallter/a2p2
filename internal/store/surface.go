package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

func (s *Store) LatestExpiredCreation(ctx context.Context, now time.Time) (int64, error) {
	var created int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(created), 0) FROM records
		WHERE reason IN ('live', 'missing') AND created <= ?`, ms(now.Add(-Retention))).Scan(&created)
	return created, err
}

const RequestNetwork = "network"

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
	historyBefore = historySelect + `AND (created, author, seq, id) < (?, ?, ?, ?) ` + historyOrder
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

const headersSince = `SELECT id, hdr FROM records ` + historyWhere + `AND created > ?`

const recordsByID = messageSelect + `WHERE room = ? AND id IN (SELECT value FROM json_each(?))`

// ReadNaming visits, in no order, the room's live messages written after since
// whose header may name one of these agents: the caller still reads To. The
// headers are searched here and not decoded, so that a long history costs
// little. Without a backslash, a name is in a header as its own bytes.
func (rd *Reader) ReadNaming(room string, agents []string, since time.Time, visit func(ReadRecord, bool)) error {
	names := make([][]byte, len(agents))
	for i, a := range agents {
		names[i] = []byte(`"` + a + `"`)
	}
	rows, err := rd.tx.Query(headersSince, room, ReasonLive, ms(since))
	if err != nil {
		return err
	}
	defer rows.Close()
	var ids []string
	var id string
	var hdr sql.RawBytes
	for rows.Next() {
		if err := rows.Scan(&id, &hdr); err != nil {
			return err
		}
		if bytes.IndexByte(hdr, '\\') >= 0 || slices.ContainsFunc(names, func(n []byte) bool { return bytes.Contains(hdr, n) }) {
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil || len(ids) == 0 {
		return err
	}
	list, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	return rd.readMessages(visit, recordsByID, room, string(list))
}

func (rd *Reader) ReadHistory(room string, p Place, limit int, visit func(ReadRecord, bool)) error {
	if p.Created.IsZero() {
		return rd.readMessages(visit, historyStart, room, ReasonLive, limit)
	}
	return rd.readMessages(visit, historyBefore, room, ReasonLive, ms(p.Created), p.Author, p.Seq, p.ID, limit)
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
