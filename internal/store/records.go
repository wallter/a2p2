package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

const (
	ReasonLive        = "live"
	ReasonExpired     = "expired"
	ReasonWithdrawn   = "withdrawn"
	ReasonNotAdmitted = "not_admitted"
	ReasonMissing     = "missing"
)

const (
	EffectOK           = "ok"
	EffectBadReference = "bad_reference"
	EffectUnresolved   = "unresolved"
)

const Retention = 30 * 24 * time.Hour

func TextExpired(created, now time.Time) bool { return !now.Before(created.Add(Retention)) }

// FutureSlack is how far ahead of its own clock a machine takes a record.
const FutureSlack = 24 * time.Hour

const MaxForksPerPosition = 3

type Outcome string

const (
	OutcomeStored       Outcome = "stored"
	OutcomeRepaired     Outcome = "repaired"
	OutcomeHeld         Outcome = "held"
	OutcomeFork         Outcome = "fork"
	OutcomeNotNext      Outcome = "not_next"
	OutcomeLinkMissing  Outcome = "link_missing"
	OutcomeTooManyHeads Outcome = "too_many_heads"
	OutcomeFuture       Outcome = "future"
)

var ErrUnverified = errors.New("record is not verified")

type NotPlaced struct{ Outcome Outcome }

func (e *NotPlaced) Error() string { return "record not placed: " + string(e.Outcome) }

type PutOpts struct {
	Now time.Time
	// Steady is the time by which text is past retention and not kept at all;
	// zero is Now. It is behind Now while the clock is in doubt.
	Steady time.Time

	MayRead bool

	Undecided bool
}

type Held struct {
	Record *core.Record
	Reason string
	Effect string
}

type Stream struct {
	Author string
	Epoch  string
	Contig int64

	Known   int64
	KnownAt time.Time
	First   *StreamStart // nil without a record
}

type Cursor struct {
	Author string
	Epoch  string
	Start  int64
	Pos    int64
	Early  int64
}

type Read struct {
	Key     string
	Version string
	Msg     string
}

type SeenPlan struct {
	Reads   []Read
	Open    []Read   // of the Reads, questions that the person still has to answer
	Closed  []string // messages that are no open question any more
	Heads   map[string][]string
	Cursors []Cursor
}

type Fork struct {
	Author string
	Epoch  string
	Seq    int64
	ID     string
	Header []byte
	Sig    []byte
	At     time.Time
}

func hook(tx *sql.Tx, point string) error {
	if ts := stateOf(tx); ts != nil && ts.s.testHook != nil {
		return ts.s.testHook(point)
	}
	return nil
}

func (s *Store) View(ctx context.Context, fn func(*Reader) error) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return s.fault(err)
	}
	defer tx.Rollback()
	txStates.Store(tx, &txState{s: s})
	defer txStates.Delete(tx)
	return s.fault(endedBy(ctx, fn(&Reader{tx: tx})))
}

func (s *Store) Seen(ctx context.Context, agent, room string, plan func(*Reader) (SeenPlan, error)) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		p, err := plan(&Reader{tx: tx})
		if err != nil {
			return err
		}
		if len(p.Reads) == 0 && len(p.Cursors) == 0 && len(p.Heads) == 0 && len(p.Closed) == 0 {
			stateOf(tx).inboxUnchanged = true
			return nil
		}
		stateOf(tx).inboxLabel = agent
		changesOnly(tx, noRoom)
		at, err := newestRowid(tx)
		if err != nil {
			return err
		}
		return p.apply(tx, agent, room, at)
	})
}

// SeenWithWrite has what an agent has seen by answering it recorded with the
// record that the running build returns, or not at all.
func (rd *Reader) SeenWithWrite(agent string, p SeenPlan) error {
	at, err := newestRowid(rd.tx)
	ts := stateOf(rd.tx)
	ts.seenBy, ts.seen, ts.seenAt = agent, p, at
	return err
}

func (p SeenPlan) apply(tx *sql.Tx, agent, room string, mark int64) error {
	readingChanged(tx, agent, room)
	for batch := range slices.Chunk(p.Reads, readingBatch) {
		if _, err := writeReads(tx, agent, room, batch); err != nil {
			return err
		}

		if err := deleteReceipts(tx, agent, room, batch); err != nil {
			return err
		}
	}
	if err := markQuestions(tx, room, p.Open, p.Closed); err != nil {
		return err
	}
	if err := hook(tx, "seen:reads"); err != nil {
		return err
	}
	for author, ids := range p.Heads {
		if _, err := tx.Exec(`DELETE FROM read_heads WHERE agent = ? AND room = ? AND author = ?`,
			agent, room, author); err != nil {
			return err
		}
		for _, id := range ids {
			if _, err := tx.Exec(`INSERT INTO read_heads (agent, room, author, record) VALUES (?,?,?,?)
				ON CONFLICT DO NOTHING`, agent, room, author, id); err != nil {
				return err
			}
		}
	}
	if err := hook(tx, "seen:heads"); err != nil {
		return err
	}
	return moveCursors(tx, agent, room, mark, p.Cursors)
}

type ForkAuthor struct {
	Author    string
	Positions int
	Newest    time.Time
}

func (s *Store) ForkAuthors(ctx context.Context, rooms []string) (map[string][]ForkAuthor, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT room, author, count(*), max(at) FROM
		(SELECT room, author, max(at) AS at FROM forks
		 WHERE room IN (SELECT value FROM json_each(?))
		 GROUP BY room, author, epoch, seq)
		GROUP BY room, author ORDER BY room, author`, jsonText(rooms))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string][]ForkAuthor)
	for rows.Next() {
		var room string
		var a ForkAuthor
		var at int64
		if err := rows.Scan(&room, &a.Author, &a.Positions, &at); err != nil {
			return nil, err
		}
		a.Newest = fromMS(at)
		out[room] = append(out[room], a)
	}
	return out, rows.Err()
}

type RecordConflict struct {
	Author, Epoch string
	Seq           int64
	Refused, Held string
	At            time.Time
}

func (s *Store) RecentConflicts(ctx context.Context, room string) ([]RecordConflict, bool, error) {
	const limit = 20
	rows, err := s.db.QueryContext(ctx, `SELECT f.author, f.epoch, f.seq, f.id, f.at, coalesce(r.id, '')
 FROM (SELECT room, author, epoch, seq, id, at FROM forks WHERE room = ?
 ORDER BY at DESC, id LIMIT ?) f
 LEFT JOIN records r USING (room, author, epoch, seq)
 ORDER BY f.at DESC, f.id`, room, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var out []RecordConflict
	for rows.Next() {
		if len(out) == limit {
			return out, true, nil
		}
		var c RecordConflict
		var at int64
		if err := rows.Scan(&c.Author, &c.Epoch, &c.Seq, &c.Refused, &at, &c.Held); err != nil {
			return nil, false, err
		}
		c.At = fromMS(at)
		out = append(out, c)
	}
	return out, false, rows.Err()
}
