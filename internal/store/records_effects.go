package store

// What becomes of a record's effects and its text: the reasons text is
// gone, the effects of refs and parents, the lookups that resolve them,
// expiry and the knowledge of peers.

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// reasonFor is the model's textGone then setBody: withdrawn, then expired by
// this machine's clock, then not admitted; otherwise live if the text is
// here (or the kind has none) and missing if not.
func reasonFor(rd *Reader, id, author string, f core.RecordFields, o PutOpts, hasBody bool) (string, error) {
	target := ""
	switch f.Kind {
	case core.KindMessage:
		target = id
	case core.KindReplace:
		target = f.Ref
	}
	if target != "" {
		var n int
		if err := rd.tx.QueryRow(sqlWithdrawsOf, f.Room, target, author).Scan(&n); err != nil {
			return "", err
		}
		if n > 0 {
			return ReasonWithdrawn, nil
		}
	}
	switch { // permission first: what is not this machine's to read is not_admitted, expired or not
	case !o.MayRead:
		return ReasonNotAdmitted, nil
	case o.Undecided:
		return ReasonMissing, nil
	case TextExpired(f.Created, o.Now):
		return ReasonExpired, nil
	case hasBody || (f.Kind != core.KindMessage && f.Kind != core.KindReplace):
		return ReasonLive, nil
	}
	return ReasonMissing, nil
}

// effectOf resolves a record's ref or parent against what is held
// (PROTOCOL section 2): a withdraw or replace needs a message by the
// same author; a handled one its author's agent may report; a reply's
// thread must be its parent's thread, or the parent's id if it has none.
func effectOf(rd *Reader, author string, f core.RecordFields) (string, error) {
	target := f.Ref
	if f.Kind == core.KindMessage {
		target = f.Parent
	}
	if target == "" {
		return EffectOK, nil
	}
	t, ok, err := rd.Record(f.Room, target)
	if err != nil || !ok {
		return EffectUnresolved, err
	}
	tf := t.Record.Fields()
	good := tf.Kind == core.KindMessage
	switch f.Kind {
	case core.KindMessage:
		want := tf.Thread
		if want == "" {
			want = t.Record.ID()
		}
		good = good && f.Thread == want
	case core.KindWithdraw, core.KindReplace:
		good = good && t.Record.Author() == author
	case core.KindHandled:
		good = good && CanHandle(tf, t.Record.Author(), author, f.Agent)
	}
	if good {
		return EffectOK, nil
	}
	return EffectBadReference, nil
}

// CanHandle says whether agent on node may report handling msg: it is an
// addressee, or msg is a room-wide post that asked and agent is not its
// author (the model's canHandle).
func CanHandle(f core.RecordFields, author, node, agent string) bool {
	if f.Kind != core.KindMessage {
		return false
	}
	if len(f.To) == 0 {
		return f.AskHandled && !(author == node && f.Agent == agent)
	}
	for _, a := range f.To {
		if a.Node == node && a.Agent == agent {
			return true
		}
	}
	return false
}

// The lookups by one key column: a record's dependants, the withdraws of
// a message, what refers to a message, its replies and its thread. Each
// seeks on the index of its key (records_ref, records_parent,
// records_thread or the primary key), so it reads only the records that
// match and not the room's history (D56). Two things would make the
// planner, which has no statistics here, read the whole room instead:
//
//   - An ORDER BY author, epoch, seq: it prefers the unique (room, author,
//     epoch, seq) index, which returns that order, over the key's. So these
//     return their rows unordered and byPosition sorts them.
//   - A term on kind: records_reading leads with (room, kind), which ties
//     with (room, key). So kind is written +kind, which no index can use.
//
// An OR of two keys is two lookups, the second leaving out in SQL what the
// first matched, so the rows decoded are exactly those the OR named, each
// once, whatever the header says.
// TestPerRecordLookupsSeekOnTheirKeyNotOnTheWholeRoom checks each plan.
const (
	whereDependantsByRef    = `WHERE room = ? AND ref = ? AND effect = ?`
	whereDependantsByParent = `WHERE room = ? AND parent = ? AND effect = ? AND ref != ?`
	sqlWithdrawsOf          = `SELECT count(*) FROM records WHERE room = ? AND ref = ? AND author = ? AND +kind = 'withdraw'`
	whereByRef              = `WHERE room = ? AND ref = ?`
	whereByParent           = `WHERE room = ? AND parent = ? AND +kind = 'message'`
	whereByThread           = `WHERE room = ? AND thread = ? AND +kind = 'message'`
	whereThreadRoot         = `WHERE room = ? AND id = ? AND +kind = 'message' AND thread != ?`
	// A withdraw drops the text of its message and of the author's
	// replacements of it, if the target is a message (or not held).
	// Both return what they changed, for the summary cache (noted).
	sqlWithdrawMessage = `UPDATE records SET body = NULL, reason = ? WHERE room = ? AND id = ? AND author = ? AND +kind = 'message'
		` + returningNoted
	sqlWithdrawReplaces = `UPDATE records SET body = NULL, reason = ? WHERE room = ? AND ref = ? AND author = ? AND +kind = 'replace'
		AND NOT EXISTS (SELECT 1 FROM records t WHERE t.room = ? AND t.id = ? AND t.kind != 'message') ` + returningNoted
)

// positioned is a record with its stored position (author, epoch, seq),
// unique in a room: the key ByRef, ByParent and ByThread sort by, read from
// the same columns SQLite's ORDER BY author, epoch, seq used.
type positioned struct {
	author, epoch string
	seq           int64
	h             Held
}

const positionedCols = `author, epoch, seq, ` + heldCols

func (rd *Reader) queryPositioned(where string, args ...any) ([]positioned, error) {
	rows, err := rd.tx.Query(`SELECT `+positionedCols+` FROM records `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []positioned
	for rows.Next() {
		var p positioned
		if p.h, err = scanHeld(rows, &p.author, &p.epoch, &p.seq); err != nil {
			return nil, err
		}
		out = append(out, p)
		rd.read++
	}
	return out, rows.Err()
}

// byPosition sorts ps as ORDER BY author, epoch, seq does (BINARY collation
// compares text bytewise, as Go compares strings) and returns the records,
// nil when there are none, as Reader.query returns.
func byPosition(ps []positioned) []Held {
	if len(ps) == 0 {
		return nil
	}
	sort.Slice(ps, func(i, j int) bool {
		a, b := ps[i], ps[j]
		if a.author != b.author {
			return a.author < b.author
		}
		if a.epoch != b.epoch {
			return a.epoch < b.epoch
		}
		return a.seq < b.seq
	})
	out := make([]Held, len(ps))
	for i, p := range ps {
		out[i] = p.h
	}
	return out
}

// resolveDependants re-resolves the records that were waiting for id,
// whatever its kind: a reference to a record of the wrong kind or author
// becomes bad_reference as soon as the target is learned.
func resolveDependants(tx *sql.Tx, rd *Reader, room, id string) error {
	deps, err := dependants(rd, room, id)
	if err != nil {
		return err
	}
	if len(deps) != 0 {
		// A resolved reply or reference can affect other recipients.
		stateOf(tx).inboxLabel = ""
	}
	for _, d := range deps {
		e, err := effectOf(rd, d.Record.Author(), d.Record.Fields())
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE records SET effect = ? WHERE room = ? AND id = ?`,
			e, room, d.Record.ID()); err != nil {
			return err
		}
	}
	return nil
}

// dependants returns the unresolved records of room whose ref or parent is
// id, each once (in no order that matters: each is re-resolved alone).
func dependants(rd *Reader, room, id string) ([]Held, error) {
	deps, err := rd.query(whereDependantsByRef, room, id, EffectUnresolved)
	if err != nil {
		return nil, err
	}
	byParent, err := rd.query(whereDependantsByParent, room, id, EffectUnresolved, id)
	return append(deps, byParent...), err
}

func idAt(tx *sql.Tx, room, author, epoch string, seq int64) (string, error) {
	var id string
	err := tx.QueryRow(`SELECT id FROM records WHERE room = ? AND author = ? AND epoch = ? AND seq = ?`,
		room, author, epoch, seq).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// SQLite matches the partial index records_expiry only when its full
// predicate is present, even in queries selecting just one reason.
// +room keeps DISTINCT from scanning the entire position index in room
// order to avoid sorting the (usually few) expired pairs.
const (
	expiryCandidates = `reason IN ('live', 'missing')`
	sqlExpireLive    = `UPDATE records SET body = NULL, reason = ? WHERE ` + expiryCandidates +
		` AND reason = 'live' AND created <= ? ` + returningNoted
	sqlMissingPairs = `SELECT DISTINCT +room, author FROM records WHERE ` + expiryCandidates +
		` AND reason = 'missing' AND created <= ?`
)

// ExpireText is the pruning pass [R6]: every record whose text is held or
// missing and whose created time is 30 days or more before now (this
// machine's clock) is marked expired, and send keys (WriteRef) and decided
// requests to send files as old are removed. Nothing turns an expired record back.
// It returns how many records changed.
// It leaves missing records alone whose room and author undecided returns
// (nil: none), read in the same transaction: whether this machine may read
// them is not decided yet. A missing record arrived before
// its retention passed (one that arrives later is stored expired); if it
// turns out to be text this machine may not read, it is not_admitted, which
// expiry never overrides [R6].
func (s *Store) ExpireText(ctx context.Context, now time.Time, undecided func(*Reader) (map[[2]string]bool, error)) (int64, error) {
	var n int64
	cutoff := ms(now.Add(-Retention))
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := pruneClientRefs(tx, now); err != nil {
			return err
		}
		if err := pruneSends(tx, now); err != nil {
			return err
		}
		var keep map[[2]string]bool
		if undecided != nil {
			var err error
			if keep, err = undecided(&Reader{tx: tx}); err != nil {
				return err
			}
		}
		const q = `UPDATE records SET body = NULL, reason = ? WHERE ` + expiryCandidates + ` AND created <= ? ` + returningNoted
		if len(keep) == 0 {
			c, err := queryNoted(tx, q, ReasonExpired, cutoff)
			n = c
			return err
		}
		// The pairs to keep are left out in Go, not as one SQL variable
		// each: a room can have more undecided pairs than SQLite takes
		// variables (F32). Live text expires in one statement. Missing
		// text past retention is expired one (room, author) pair at a
		// time, for the pairs not kept: one statement per such pair, on
		// the (room, author) prefix of the records position index.
		var err error
		if n, err = queryNoted(tx, sqlExpireLive, ReasonExpired, cutoff); err != nil {
			return err
		}
		rows, err := tx.Query(sqlMissingPairs, cutoff)
		if err != nil {
			return err
		}
		var pairs [][2]string
		for rows.Next() {
			var k [2]string
			if err := rows.Scan(&k[0], &k[1]); err != nil {
				rows.Close()
				return err
			}
			if !keep[k] {
				pairs = append(pairs, k)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, k := range pairs {
			c, err := queryNoted(tx, `UPDATE records SET body = NULL, reason = ? WHERE reason = 'missing' AND created <= ?
				AND room = ? AND author = ? `+returningNoted, ReasonExpired, cutoff, k[0], k[1])
			if err != nil {
				return err
			}
			n += c
		}
		return nil
	})
	return n, err
}

// NoteKnown records that a peer reported holding stream (author, epoch) of
// room up to position known, learned at at. A stream not held yet is
// created with contig 0. Known only grows.
func (s *Store) NoteKnown(ctx context.Context, room, author, epoch string, known int64, at time.Time) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO streams (room, author, epoch, contig, known, known_at) VALUES (?,?,?,0,?,?)
			ON CONFLICT (room, author, epoch) DO UPDATE SET known = excluded.known, known_at = excluded.known_at
			WHERE excluded.known > streams.known`, room, author, epoch, known, ms(at))
		return err
	})
}
