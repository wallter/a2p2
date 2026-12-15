package store

// The Reader: one consistent read of the store's records, streams,
// cursors, confirmations and fork evidence.

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// Reader reads one consistent state inside a transaction. It is only valid
// inside the View, Write or Seen call that made it.
type Reader struct {
	tx   *sql.Tx
	read int // records read through query and Record
}

// RecordsRead is how many records rd has read through RecordsFrom,
// RecordsFromN, Record and the other reads of whole records: what a test
// counts to tell that a read is bounded.
func (rd *Reader) RecordsRead() int { return rd.read }

const heldCols = `hdr, sig, body, reason, effect`

// scanHeld scans heldCols, after the columns pre names when there are any.
func scanHeld(sc interface{ Scan(...any) error }, pre ...any) (Held, error) {
	var hdr, sig, body []byte
	var h Held
	// RecordFromParts copies all three slices before the next Next or
	// Scan. Borrow them for batch reads to avoid a second full copy.
	// QueryRow closes its rows inside Scan, so it needs owned bytes.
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
		// Never include bytes: a stored record that no longer parses is
		// corruption, reported by its check only.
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

// Record returns the record with id in room, if held.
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

// RecordsFrom returns the records of one stream at position from and after,
// in order.
func (rd *Reader) RecordsFrom(room, author, epoch string, from int64) ([]Held, error) {
	return rd.query(`WHERE room = ? AND author = ? AND epoch = ? AND seq >= ? ORDER BY seq`,
		room, author, epoch, from)
}

const streamRange = `WHERE room = ? AND author = ? AND epoch = ? AND seq >= ? ORDER BY seq LIMIT ?`

// RecordsFromN is RecordsFrom of at most n records: what a page can carry
// of a stream, without reading the rest of it.
func (rd *Reader) RecordsFromN(room, author, epoch string, from int64, n int) ([]Held, error) {
	return rd.query(streamRange, room, author, epoch, from, n)
}

// ReadRecord contains everything a local reader uses from a stored record.
type ReadRecord struct {
	Fields                     core.RecordFields
	ID, Author, Reason, Effect string
}

// ReadStream reads a bounded run like RecordsFromN, leaving signatures
// in SQLite. The decoder owns all fields before Rows.Next reuses the bytes.
func (rd *Reader) ReadStream(room, author, epoch string, from int64, n int) ([]ReadRecord, error) {
	if n <= 0 {
		return nil, nil
	}
	rows, err := rd.tx.Query(`SELECT hdr, octet_length(sig), body, reason, effect FROM records `+streamRange,
		room, author, epoch, from, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var header, body sql.RawBytes
	var sigLen int
	var r ReadRecord
	out := make([]ReadRecord, 0, min(n, 32))
	for rows.Next() {
		if err := rows.Scan(&header, &sigLen, &body, &r.Reason, &r.Effect); err != nil {
			return nil, err
		}
		r.Fields, r.ID, r.Author, err = core.StoredRecordFields(header, sigLen, body)
		if err != nil {
			return nil, fmt.Errorf("stored record does not parse: %w", err)
		}
		out = append(out, r)
		rd.read++
	}
	return out, rows.Err()
}

// ByRef returns the records whose ref is id (handled, withdraw, replace),
// whatever their effect, ordered by position.
func (rd *Reader) ByRef(room, id string) ([]Held, error) {
	ps, err := rd.queryPositioned(whereByRef, room, id)
	return byPosition(ps), err
}

// ByParent returns the messages whose parent is id, whatever their effect.
func (rd *Reader) ByParent(room, id string) ([]Held, error) {
	ps, err := rd.queryPositioned(whereByParent, room, id)
	return byPosition(ps), err
}

// ByThread returns the messages that name root as their thread, and root,
// whatever their effect.
func (rd *Reader) ByThread(room, root string) ([]Held, error) {
	ps, err := rd.queryPositioned(whereByThread, room, root)
	if err != nil {
		return nil, err
	}
	r, err := rd.queryPositioned(whereThreadRoot, room, root, root)
	if err != nil {
		return nil, err
	}
	return byPosition(append(ps, r...)), nil
}

// Streams returns every stream of room, held or only known, with its first
// record when held, ordered by author then epoch.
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

// ForkPositions is how many positions of record streams in room hold fork
// evidence: places where a second, different record was refused.
func (rd *Reader) ForkPositions(room string) (int, error) {
	var n int
	err := rd.tx.QueryRow(`SELECT count(*) FROM (SELECT 1 FROM forks WHERE room = ? GROUP BY author, epoch, seq)`, room).Scan(&n)
	return n, err
}

// ForkAuthor is one author machine whose record streams in a room hold fork
// evidence: how many positions, and when the newest evidence was recorded.
type ForkAuthor struct {
	Author    string
	Positions int
	Newest    time.Time
}

// ForkAuthors lists, by author, the fork evidence of room's record streams.
func (rd *Reader) ForkAuthors(room string) ([]ForkAuthor, error) {
	rows, err := rd.tx.Query(`SELECT author, count(*), max(at) FROM
		(SELECT author, max(at) AS at FROM forks WHERE room = ? GROUP BY author, epoch, seq)
		GROUP BY author ORDER BY author`, room)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ForkAuthor
	for rows.Next() {
		var a ForkAuthor
		var at int64
		if err := rows.Scan(&a.Author, &a.Positions, &at); err != nil {
			return nil, err
		}
		a.Newest = fromMS(at)
		out = append(out, a)
	}
	return out, rows.Err()
}

// Forks returns the fork evidence kept for one position.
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

// Registered reports whether agent is registered.
func (rd *Reader) Registered(agent string) (bool, error) {
	var n int
	err := rd.tx.QueryRow(`SELECT count(*) FROM registrations WHERE agent = ?`, agent).Scan(&n)
	return n > 0, err
}

// Cursors returns agent's cursors in room.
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

// Read returns agent's confirmation of key in room, if any.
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

// HasRead reports whether agent has confirmed anything in any room (one
// lookup on the leading column of the reads primary key).
func (rd *Reader) HasRead(agent string) (bool, error) {
	var one int
	err := rd.tx.QueryRow(`SELECT 1 FROM reads WHERE agent = ? LIMIT 1`, agent).Scan(&one)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return false, nil
	case err != nil:
		return false, err
	}
	return true, nil
}

// ReadsOf returns agent's confirmations in room of entries concerning
// message msg (by index).
func (rd *Reader) ReadsOf(agent, room, msg string) ([]Read, error) {
	return rd.reads(`WHERE agent = ? AND room = ? AND msg = ? ORDER BY key`, agent, room, msg)
}

// Reads returns all of agent's confirmations in room.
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

// ReadHeads returns, per author, the records agent confirmed that no other
// confirmed record of that author follows.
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
