package store

// Signed records, streams, fork evidence and per-agent reading state
// (DESIGN sections 2, 5 and 6; PROTOCOL section 8). This file is
// migration 2 and the methods over it. Migration 10 (notice.go) drops the
// v0.2 tables.
//
// This file holds the vocabulary of records and the View and Seen every
// part uses; seeding, placement, effects and the Reader are in the
// records_seed.go, records_place.go, records_effects.go and
// records_reader.go files.

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// Reasons a held record has, or lacks, its text [R6]. Every reason but
// ReasonMissing rests on this machine's own evidence.
const (
	ReasonLive        = "live"         // text here (or the kind has none)
	ReasonExpired     = "expired"      // this machine's clock passed 30 days once; never undone
	ReasonWithdrawn   = "withdrawn"    // a withdraw by the same author is held
	ReasonNotAdmitted = "not_admitted" // this machine may not read it
	ReasonMissing     = "missing"      // text not here yet; any holder may repair it
)

// Effects of a record's ref or parent (PROTOCOL section 2, after
// placement). Records of other rooms are never targets. Only a record whose
// effect is ok counts.
const (
	EffectOK           = "ok"
	EffectBadReference = "bad_reference"
	EffectUnresolved   = "unresolved" // the target is not held yet
)

// Retention is how long text is kept: 30 days after its created time, by
// this machine's clock [R6].
const Retention = 30 * 24 * time.Hour

// TextExpired reports whether text created at created is past retention at now.
func TextExpired(created, now time.Time) bool { return !now.Before(created.Add(Retention)) }

// futureSlack is how far ahead of this machine's clock a record may be dated
// and still be stored (PROTOCOL P1).
const futureSlack = 24 * time.Hour

// MaxForksPerPosition bounds the fork evidence kept: at most this many
// refused records for one position of one stream.
const MaxForksPerPosition = 3

// Outcome is what placement did with a record (PROTOCOL P1 to P8).
// Only OutcomeStored and OutcomeRepaired change records.
type Outcome string

const (
	OutcomeStored       Outcome = "stored"         // P8: the next position of its stream [R4]
	OutcomeRepaired     Outcome = "repaired"       // P2: text for a header held without it
	OutcomeHeld         Outcome = "held"           // P3: the same record again: nothing to do
	OutcomeFork         Outcome = "fork"           // P4, P6: a different record at a held position; kept as evidence
	OutcomeNotNext      Outcome = "not_next"       // P5: not the next position of its stream
	OutcomeLinkMissing  Outcome = "link_missing"   // P7: a first record whose links are not all held
	OutcomeTooManyHeads Outcome = "too_many_heads" // P7b: the author would have more than MaxHeadsPerAuthor heads
	OutcomeFuture       Outcome = "future"         // P1: dated more than 24 h ahead
)

// ErrUnverified is returned for a nil or empty verified record.
var ErrUnverified = errors.New("record is not verified")

// NotPlaced is Write's error when the record its build step returned was
// not stored; nothing was written.
type NotPlaced struct{ Outcome Outcome }

func (e *NotPlaced) Error() string { return "record not placed: " + string(e.Outcome) }

// PutOpts are the facts about this machine that placement needs.
type PutOpts struct {
	Now time.Time
	// MayRead says this machine may hold the record's text (its history
	// permission). False stores the header as not_admitted. Local writes
	// always may.
	MayRead bool
	// Undecided says whether this machine may hold the text is not known
	// yet (a head of its admission frontier is not held): the header is
	// stored as missing whatever its age, and decided when the head
	// arrives.
	Undecided bool
}

// Held is one record as this machine holds it: the signed header (verified
// when it was stored), the body when Reason is live and the kind has one,
// and what its reference does. Reason is the durable mark; a reader also
// treats text past Retention as expired (see TextExpired).
type Held struct {
	Record *core.Record
	Reason string
	Effect string
}

// Stream is one stream of one author: every position in [1, Contig] is
// held. A stream can be known (from a peer's report) before anything of it
// is held: then Contig is 0 and First is empty.
type Stream struct {
	Author string
	Epoch  string
	Contig int64
	// Known is the highest position a peer reported, and KnownAt when this
	// machine learned it.
	Known   int64
	KnownAt time.Time
	First   Held // the record at position 1, whose links order the stream
}

// Cursor is one agent's place in one stream [R7]: every position at or below
// Pos is resolved for the agent; Start is where its time began. Early, at
// or below Start, is where its time began for messages addressed to it: a
// position above Early and at or below Start is in the agent's time only
// if it holds a message addressed to the agent (Register; D73).
// Early is Start for every cursor but a registration's.
type Cursor struct {
	Author string
	Epoch  string
	Start  int64
	Pos    int64
	Early  int64
}

// Read is one confirmed inbox entry: its key, the version of the text shown
// (a record id; empty for notices without text) and the message it
// concerns.
type Read struct {
	Key     string
	Version string
	Msg     string
}

// SeenPlan is what an agent's confirmation writes: the reads it confirms,
// its heads per author (each author listed replaces that author's heads)
// and cursors to move.
type SeenPlan struct {
	Reads   []Read
	Heads   map[string][]string
	Cursors []Cursor
}

// Fork is one refused record kept as evidence of a fork.
type Fork struct {
	Author string
	Epoch  string
	Seq    int64
	ID     string
	Header []byte
	Sig    []byte
	At     time.Time
}

// testHook, when set by a test, runs between the statements of a write and
// can fail it there, to show that a failure leaves nothing half applied.
var testHook func(point string) error

func hook(point string) error {
	if testHook != nil {
		return testHook(point)
	}
	return nil
}

// View runs fn with a Reader over one read-only transaction, so everything
// it reads is one consistent state. Nothing is written.
func (s *Store) View(ctx context.Context, fn func(*Reader) error) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	if h := txHook; h != nil {
		defer h(false, time.Now())
	}
	defer tx.Rollback()
	txStates.Store(tx, &txState{s: s})
	defer txStates.Delete(tx)
	return endedBy(ctx, fn(&Reader{tx: tx}))
}

// Seen runs plan over the current state, inside one write transaction, and
// applies the reads, heads and cursors it returns [R7]. The plan decides
// which confirmations are valid; a read confirmed again takes the new
// version.
func (s *Store) Seen(ctx context.Context, agent, room string, plan func(*Reader) (SeenPlan, error)) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		p, err := plan(&Reader{tx: tx})
		if err != nil {
			return err
		}
		if len(p.Reads) == 0 && len(p.Cursors) == 0 && len(p.Heads) == 0 {
			stateOf(tx).inboxUnchanged = true
			return nil
		}
		stateOf(tx).inboxLabel = agent
		for batch := range slices.Chunk(p.Reads, readingBatch) {
			if _, err := writeReadingBatch(tx, putReads, agent, room, batch); err != nil {
				return err
			}
			// The confirmations replace their receipts (shown.go).
			if err := deleteReceipts(tx, agent, room, batch); err != nil {
				return err
			}
		}
		if err := hook("seen:reads"); err != nil {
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
		if err := hook("seen:heads"); err != nil {
			return err
		}
		for _, c := range p.Cursors {
			var early any // NULL: start
			if c.Early != c.Start {
				early = c.Early
			}
			if _, err := tx.Exec(`INSERT INTO cursors (agent, room, author, epoch, start, pos, early) VALUES (?,?,?,?,?,?,?)
				ON CONFLICT (agent, room, author, epoch) DO UPDATE SET pos = excluded.pos`,
				agent, room, c.Author, c.Epoch, c.Start, c.Pos, early); err != nil {
				return err
			}
		}
		return nil
	})
}

// ForkAuthor is one author machine whose record streams in a room hold fork
// evidence: how many positions, and when the newest evidence was recorded.
type ForkAuthor struct {
	Author    string
	Positions int
	Newest    time.Time
}

// ForkAuthors groups evidence for the requested rooms in one read.
// Several conflicting headers at one stream position count only once.
// Within each room the authors are ordered by their full machine key.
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

// RecordConflict identifies one refused record. Held is the record now at
// that position, if any. A predecessor mismatch (P6) can leave it empty.
type RecordConflict struct {
	Author, Epoch string
	Seq           int64
	Refused, Held string
	At            time.Time
}

// RecentConflicts limits the evidence before looking up held records.
// The room overview and the periodic status query need neither lookup.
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
