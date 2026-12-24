// How far each agent has read. A stream only grows at its end and rowids follow
// the order in which this machine stored the records, so one rowid, a mark, says
// a position in every stream. Rows of their own are only for streams of which
// the marks would say something else (docs/design/06a-inbox.md, "Positions").

package store

import (
	"cmp"
	"database/sql"
	"errors"
	"sort"
)

// noPosition is the pos of a stream that a mark covers although the agent's
// place in it is not known.
const noPosition = -1

const newestRow = `(SELECT coalesce(max(rowid), 0) FROM records)`

func newestRowid(tx *sql.Tx) (n int64, err error) {
	err = tx.QueryRow(`SELECT ` + newestRow).Scan(&n)
	return n, err
}

// streamPlace is an agent's position in one stream, as the row and the marks say.
type streamPlace struct {
	Cursor
	known       bool // the agent has a position
	stored      bool // in a row of its own
	contig      int64
	first, last int64 // the rowids of the stream's first and last record
	room        string
}

// readMarks are the marks of an agent in a room: when it registered, and its
// last Seen there.
type readMarks struct{ since, seen int64 }

func (rd *Reader) marks(agent, room string) (m readMarks, registered bool, err error) {
	err = rd.tx.QueryRow(`SELECT r.since, coalesce(c.pos, r.since) FROM registrations r
		LEFT JOIN cursors c ON c.agent = r.agent AND c.room = ? AND c.author = '' AND c.epoch = ''
		WHERE r.agent = ?`, room, agent).Scan(&m.since, &m.seen)
	if errors.Is(err, sql.ErrNoRows) {
		return m, false, nil
	}
	return m, err == nil, err
}

const sqlPlaces = `SELECT s.author, s.epoch, s.contig, f.rowid, l.rowid, c.start, c.pos, c.early
	FROM streams s
	JOIN records f ON f.room = s.room AND f.author = s.author AND f.epoch = s.epoch AND f.seq = 1
	JOIN records l ON l.room = s.room AND l.author = s.author AND l.epoch = s.epoch AND l.seq = s.contig
	LEFT JOIN cursors c ON c.agent = ? AND c.room = s.room AND c.author = s.author AND c.epoch = s.epoch
	WHERE s.room = ? ORDER BY s.author, s.epoch`

// places are the agent's positions in the streams of the room that hold a record.
func (rd *Reader) places(agent, room string, m readMarks) ([]streamPlace, error) {
	out, err := queryAll(rd.tx, sqlPlaces, func(rows *sql.Rows) (streamPlace, error) {
		p := streamPlace{room: room}
		var start, pos, early sql.NullInt64
		err := rows.Scan(&p.Author, &p.Epoch, &p.contig, &p.first, &p.last, &start, &pos, &early)
		p.stored, p.known = pos.Valid, pos.Int64 >= 0
		p.Start, p.Pos, p.Early = start.Int64, pos.Int64, start.Int64
		if early.Valid {
			p.Early = early.Int64
		}
		return p, err
	}, agent, room)
	if err != nil {
		return nil, err
	}
	for i := range out {
		p := &out[i]
		if p.stored {
			continue
		}
		if p.Pos, err = rd.positionAt(p, m.seen); err != nil {
			return nil, err
		}
		if p.Start, err = rd.positionAt(p, m.since); err != nil {
			return nil, err
		}
		p.Early, p.known = p.Start, p.Pos > 0
	}
	return out, nil
}

// positionAt is how many records of the stream the mark covers.
func (rd *Reader) positionAt(p *streamPlace, mark int64) (int64, error) {
	switch {
	case mark >= p.last:
		return p.contig, nil
	case mark < p.first:
		return 0, nil
	}
	st, err := rd.tx.Prepare(`SELECT rowid FROM records WHERE room = ? AND author = ? AND epoch = ? AND seq = ?`)
	if err != nil {
		return 0, err
	}
	defer st.Close()
	n := sort.Search(int(p.contig), func(i int) bool {
		var row int64
		err = cmp.Or(err, st.QueryRow(p.room, p.Author, p.Epoch, i+1).Scan(&row))
		return row > mark
	})
	return int64(n), err
}

// Cursors are the agent's positions in the streams of the room where it has one.
func (rd *Reader) Cursors(agent, room string) ([]Cursor, error) {
	m, registered, err := rd.marks(agent, room)
	if err != nil || !registered {
		return nil, err
	}
	places, err := rd.places(agent, room, m)
	if err != nil {
		return nil, err
	}
	var out []Cursor
	for _, p := range places {
		if p.known {
			out = append(out, p.Cursor)
		}
	}
	return out, nil
}

// moveCursors sets the positions and the agent's mark in the room, and keeps
// rows only for the streams of which the marks do not say the same.
func moveCursors(tx *sql.Tx, agent, room string, mark int64, moved []Cursor) error {
	rd := &Reader{tx: tx}
	m, registered, err := rd.marks(agent, room)
	if err != nil || !registered {
		return err
	}
	places, err := rd.places(agent, room, m)
	if err != nil {
		return err
	}
	to := make(map[[2]string]Cursor, len(moved))
	for _, c := range moved {
		to[[2]string{c.Author, c.Epoch}] = c
	}
	for i := range places {
		p := &places[i]
		c, set := to[[2]string{p.Author, p.Epoch}]
		if set {
			p.Pos = c.Pos
			if !p.known { // else where its time began stays
				p.Start, p.Early, p.known = c.Start, c.Early, true
			}
		}
		if err := rd.keepPlace(agent, p, m.since, mark, set); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`INSERT INTO cursors (agent, room, author, epoch, start, pos) VALUES (?,?,'','',0,?)
		ON CONFLICT DO UPDATE SET pos = excluded.pos`, agent, room, mark)
	return err
}

// keepPlace writes the row of the stream, or drops it if the marks say the same.
func (rd *Reader) keepPlace(agent string, p *streamPlace, since, mark int64, moved bool) error {
	end, err := rd.positionAt(p, mark)
	if err != nil {
		return err
	}
	implied := !p.known && end == 0
	if p.known && p.Pos == end && end > 0 && p.Early == p.Start {
		start, err := rd.positionAt(p, since)
		if err != nil {
			return err
		}
		implied = p.Start == start
	}
	switch {
	case implied && p.stored:
		_, err = rd.tx.Exec(`DELETE FROM cursors WHERE agent = ? AND room = ? AND author = ? AND epoch = ?`,
			agent, p.room, p.Author, p.Epoch)
	case !implied && (moved || !p.stored):
		err = putPlace(rd.tx, agent, p)
	}
	return err
}

func putPlace(tx *sql.Tx, agent string, p *streamPlace) error {
	var early any
	start, pos := p.Start, p.Pos
	switch {
	case !p.known:
		start, pos = 0, noPosition
	case p.Early != p.Start:
		early = p.Early
	}
	_, err := tx.Exec(`INSERT INTO cursors (agent, room, author, epoch, start, pos, early) VALUES (?,?,?,?,?,?,?)
		ON CONFLICT DO UPDATE SET start = excluded.start, pos = excluded.pos, early = excluded.early`,
		agent, p.room, p.Author, p.Epoch, start, pos, early)
	return err
}

// startStream has every agent without a position in the stream start after its
// first n records.
func startStream(tx *sql.Tx, room string, s Stream, n int64) error {
	agents, err := queryStrings(tx, `INSERT INTO cursors (agent, room, author, epoch, start, pos)
		SELECT r.agent, ?1, ?2, ?3, ?4, ?4 FROM registrations r
		LEFT JOIN cursors c ON c.agent = r.agent AND c.room = ?1 AND c.author = '' AND c.epoch = ''
		LEFT JOIN cursors o ON o.agent = r.agent AND o.room = ?1 AND o.author = ?2 AND o.epoch = ?3
		WHERE CASE WHEN o.pos IS NULL THEN coalesce(c.pos, r.since) < coalesce((SELECT rowid FROM records
			WHERE room = ?1 AND author = ?2 AND epoch = ?3 AND seq = 1), 9e18) ELSE o.pos < 0 END
		ON CONFLICT DO UPDATE SET start = excluded.start, pos = excluded.pos, early = NULL
		RETURNING agent`, room, s.Author, s.Epoch, n)
	for _, a := range agents {
		readingChanged(tx, a, room)
	}
	return err
}

// lowerMarks keeps the marks true after records were deleted: SQLite gives the
// highest rowids again.
func lowerMarks(tx *sql.Tx) error {
	for _, q := range []string{
		`UPDATE registrations SET since = ` + newestRow + ` WHERE since > ` + newestRow,
		`UPDATE cursors SET pos = ` + newestRow + ` WHERE author = '' AND pos > ` + newestRow,
	} {
		if _, err := tx.Exec(q); err != nil {
			return err
		}
	}
	return nil
}
