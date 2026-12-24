package store

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"

	"github.com/wallter/a2p2/internal/core"
)

type Reader struct {
	tx   *sql.Tx
	read int
}

func (rd *Reader) RecordsRead() int { return rd.read }

const heldCols = `hdr, sig, body, reason, effect`

func scanHeld(sc interface{ Scan(...any) error }, pre ...any) (Held, error) {
	var hdr, sig, body []byte
	var h Held

	if _, batch := sc.(*sql.Rows); batch {
		pre = append(pre, (*sql.RawBytes)(&hdr), (*sql.RawBytes)(&sig), (*sql.RawBytes)(&body), &h.Reason, &h.Effect)
	} else {
		pre = append(pre, &hdr, &sig, &body, &h.Reason, &h.Effect)
	}
	if err := sc.Scan(pre...); err != nil {
		return Held{}, err
	}
	r, err := core.RecordFromParts(hdr, sig, body)
	if err != nil {

		return Held{}, fmt.Errorf("stored record does not parse: %w", err)
	}
	h.Record = r
	return h, nil
}

func (rd *Reader) query(where string, args ...any) ([]Held, error) {
	rows, err := rd.tx.Query(`SELECT `+heldCols+` FROM records `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Held
	for rows.Next() {
		h, err := scanHeld(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
		rd.read++
	}
	return out, rows.Err()
}

func (rd *Reader) Record(room, id string) (Held, bool, error) {
	h, err := scanHeld(rd.tx.QueryRow(`SELECT `+heldCols+` FROM records WHERE room = ? AND id = ?`, room, id))
	rd.read++
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return Held{}, false, nil
	case err != nil:
		return Held{}, false, err
	}
	return h, true, nil
}

const (
	streamRange = `WHERE room = ? AND author = ? AND epoch = ? AND seq >= ? ORDER BY seq LIMIT ?`
	streamAt    = `WHERE room = ? AND author = ? AND epoch = ? AND seq IN (SELECT value FROM json_each(?)) ORDER BY seq`
)

func (rd *Reader) RecordsFromN(room, author, epoch string, from int64, n int) ([]Held, error) {
	return rd.query(streamRange, room, author, epoch, from, n)
}

type ReadRecord struct {
	Fields                     core.RecordFields
	ID, Author, Reason, Effect string
}

const localSelect = `SELECT hdr, octet_length(sig), body, reason, effect FROM records `

// ReadStream returns the records at these positions of a stream, in its order.
func (rd *Reader) ReadStream(room, author, epoch string, at []int64) ([]ReadRecord, error) {
	if len(at) == 0 {
		return nil, nil
	}
	return rd.readLocal(len(at), streamAt, room, author, epoch, jsonText(at))
}

func (rd *Reader) readLocal(capacity int, where string, args ...any) ([]ReadRecord, error) {
	rows, err := rd.tx.Query(localSelect+where, args...)
	if err != nil {
		return nil, err
	}
	var out []ReadRecord
	if capacity > 0 {
		out = make([]ReadRecord, 0, capacity)
	}
	err = rd.readRows(rows, false, func(r ReadRecord, _ bool) {
		out = append(out, r)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

const messageSelect = `SELECT hdr, octet_length(sig), body, reason, effect,
	EXISTS (SELECT 1 FROM records AS t WHERE t.room = records.room AND t.ref = records.id)
	FROM records `
const fullThread = messageSelect + whereByThread + " UNION ALL " + messageSelect + whereThreadRoot

const traceRecord = messageSelect + `WHERE room = ? AND id = ?`

func (rd *Reader) ReadTraceRecord(room, id string, visit func(ReadRecord, bool)) error {
	return rd.readMessages(visit, traceRecord, room, id)
}

func (rd *Reader) ReadThread(room, root string, visit func(r ReadRecord, referenced bool)) error {
	return rd.readMessages(visit, fullThread, room, root, room, root, root)
}

func (rd *Reader) readMessages(visit func(ReadRecord, bool), query string, args ...any) error {
	rows, err := rd.tx.Query(query, args...)
	if err != nil {
		return err
	}
	return rd.readRows(rows, true, visit)
}

func (rd *Reader) readRows(rows *sql.Rows, withRefs bool, visit func(ReadRecord, bool)) error {
	defer rows.Close()

	if !rows.Next() {
		return rows.Err()
	}
	var header, body sql.RawBytes
	var sigLen int
	var r ReadRecord
	var referenced bool
	var decoder core.StoredRecordDecoder
	dest := []any{&header, &sigLen, &body, &r.Reason, &r.Effect, &referenced}
	if !withRefs {
		dest = dest[:5]
	}
	for {
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		var err error
		r.Fields, r.ID, r.Author, err = decoder.Decode(header, sigLen, body)
		if err != nil {
			return fmt.Errorf("stored record does not parse: %w", err)
		}
		rd.read++
		visit(r, referenced)
		if !rows.Next() {
			return rows.Err()
		}
	}
}

func (rd *Reader) ReadRefs(room, id string) ([]ReadRecord, error) {
	rs, err := rd.readLocal(0, whereByRef, room, id)
	if err != nil {
		return nil, err
	}
	if len(rs) > 1 {
		sortPositions(rs)
	}
	return rs, nil
}

func sortPositions(rs []ReadRecord) {
	sort.Slice(rs, func(i, j int) bool {
		a, b := &rs[i], &rs[j]
		if a.Author != b.Author {
			return a.Author < b.Author
		}
		if a.Fields.Epoch != b.Fields.Epoch {
			return a.Fields.Epoch < b.Fields.Epoch
		}
		return a.Fields.Seq < b.Fields.Seq
	})
}

func (rd *Reader) Streams(room string) ([]Stream, error) {
	rows, err := rd.tx.Query(`SELECT s.author, s.epoch, s.contig, s.known, s.known_at, r.hdr, r.sig, r.body, r.reason, r.effect
		FROM streams s LEFT JOIN records r ON r.room = s.room AND r.author = s.author AND r.epoch = s.epoch AND r.seq = 1
		WHERE s.room = ? ORDER BY s.author, s.epoch`, room)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Stream
	for rows.Next() {
		var s Stream
		var hdr, sig, body []byte
		var knownAt int64
		var reason, effect sql.NullString
		if err := rows.Scan(&s.Author, &s.Epoch, &s.Contig, &s.Known, &knownAt, &hdr, &sig, &body, &reason, &effect); err != nil {
			return nil, err
		}
		if hdr != nil {
			r, err := core.RecordFromParts(hdr, sig, body)
			if err != nil {
				return nil, fmt.Errorf("stored record does not parse: %w", err)
			}
			s.First = Held{Record: r, Reason: reason.String, Effect: effect.String}
			rd.read++
		}
		if knownAt != 0 {
			s.KnownAt = fromMS(knownAt)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (rd *Reader) Forks(room, author, epoch string, seq int64) ([]Fork, error) {
	rows, err := rd.tx.Query(`SELECT id, hdr, sig, at FROM forks WHERE room = ? AND author = ? AND epoch = ? AND seq = ?
		ORDER BY id`, room, author, epoch, seq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Fork
	for rows.Next() {
		f := Fork{Author: author, Epoch: epoch, Seq: seq}
		var at int64
		if err := rows.Scan(&f.ID, &f.Header, &f.Sig, &at); err != nil {
			return nil, err
		}
		f.At = fromMS(at)
		out = append(out, f)
	}
	return out, rows.Err()
}

func (rd *Reader) Registered(agent string) (bool, error) {
	var n int
	err := rd.tx.QueryRow(`SELECT count(*) FROM registrations WHERE agent = ?`, agent).Scan(&n)
	return n > 0, err
}

const caughtUp = `SELECT CASE WHEN NOT EXISTS (
 SELECT 1 FROM streams s WHERE s.room = ?1 AND (s.known > s.contig OR (s.author != ?2 AND NOT EXISTS (
  SELECT 1 FROM room_members m WHERE m.room = s.room AND m.node = s.author AND m.admitted = 1)))
 ) AND (?3 >= 0 AND ?3 = (SELECT total(contig) FROM streams WHERE room = ?1) OR NOT EXISTS (
 SELECT 1 FROM streams s LEFT JOIN cursors c
 ON c.agent = r.agent AND c.room = s.room AND c.author = s.author AND c.epoch = s.epoch
 WHERE s.room = ?1 AND s.contig > coalesce(c.pos, 0)))
 THEN coalesce((SELECT level FROM levels WHERE agent = r.agent AND room = ?1), (SELECT level FROM levels WHERE agent = r.agent AND room = ''), 'all')
 ELSE '' END
 FROM registrations r WHERE r.agent = ?4`

// CaughtUpLevel is the agent's level in the room if no stream there can hold
// anything for it, else empty. silentAt is the sum of the stream lengths up to
// which the caller knows that nothing does, or -1.
func (rd *Reader) CaughtUpLevel(agent, room, self string, silentAt int64) (string, error) {
	var level string
	err := rd.tx.Stmt(stateOf(rd.tx).s.caughtUp).QueryRow(room, self, silentAt, agent).Scan(&level)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return level, err
}

func (rd *Reader) Cursors(agent, room string) ([]Cursor, error) {
	rows, err := rd.tx.Query(`SELECT author, epoch, start, pos, coalesce(early, start) FROM cursors
		WHERE agent = ? AND room = ? ORDER BY author, epoch`, agent, room)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Cursor
	for rows.Next() {
		var c Cursor
		if err := rows.Scan(&c.Author, &c.Epoch, &c.Start, &c.Pos, &c.Early); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (rd *Reader) Read(agent, room, key string) (Read, bool, error) {
	r := Read{Key: key}
	err := rd.tx.QueryRow(`SELECT version, msg FROM reads WHERE agent = ? AND room = ? AND key = ?`,
		agent, room, key).Scan(&r.Version, &r.Msg)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return Read{}, false, nil
	case err != nil:
		return Read{}, false, err
	}
	return r, true, nil
}

func (rd *Reader) ReadsOf(agent, room, msg string) ([]Read, error) {
	return rd.reads(`WHERE agent = ? AND room = ? AND msg = ? ORDER BY key`, agent, room, msg)
}

func (rd *Reader) Reads(agent, room string) ([]Read, error) {
	return rd.reads(`WHERE agent = ? AND room = ? ORDER BY key`, agent, room)
}

func (rd *Reader) reads(where string, args ...any) ([]Read, error) {
	rows, err := rd.tx.Query(`SELECT key, version, msg FROM reads `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Read
	for rows.Next() {
		var r Read
		if err := rows.Scan(&r.Key, &r.Version, &r.Msg); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (rd *Reader) ReadHeads(agent, room string) (map[string][]string, error) {
	rows, err := rd.tx.Query(`SELECT author, record FROM read_heads WHERE agent = ? AND room = ?
		ORDER BY author, record`, agent, room)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var a, id string
		if err := rows.Scan(&a, &id); err != nil {
			return nil, err
		}
		out[a] = append(out[a], id)
	}
	return out, rows.Err()
}
