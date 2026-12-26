package store

import (
	"cmp"
	"database/sql"
	"slices"
	"sort"
	"sync"
	"time"
)

type textNote struct {
	room, author, epoch, id, reason string
	seq, created                    int64
}

type txState struct {
	inboxLabel     string
	inboxUnchanged bool
	view           *string // changesOnly
	nothing        bool    // no row changed, so nobody is told
	s              *Store
	write          bool
	notes          []textNote
	dates          dateChanges
	drop           map[string]bool
	deferHeads     bool
	seenBy         string // SeenWithWrite
	seen           SeenPlan
	seenAt         int64 // the newest record when it was planned
}

var txStates sync.Map

func stateOf(tx *sql.Tx) *txState {
	if v, ok := txStates.Load(tx); ok {
		return v.(*txState)
	}
	return nil
}

func noteText(tx *sql.Tx, n textNote) {
	if ts := stateOf(tx); ts != nil && ts.write {
		ts.notes = append(ts.notes, n)
	}
}

func dropText(tx *sql.Tx, room string) {
	if ts := stateOf(tx); ts != nil && ts.write {
		if ts.drop == nil {
			ts.drop = map[string]bool{}
		}
		ts.drop[room] = true
	}
}

const returningNoted = `RETURNING room, author, epoch, id, reason, seq, created`

func queryNoted(tx *sql.Tx, q string, args ...any) (int64, error) {
	rows, err := tx.Query(q, args...)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var c int64
	for rows.Next() {
		var n textNote
		if err := rows.Scan(&n.room, &n.author, &n.epoch, &n.id, &n.reason, &n.seq, &n.created); err != nil {
			return c, err
		}
		noteText(tx, n)
		c++
	}
	return c, rows.Err()
}

func execNoted(tx *sql.Tx, q string, args ...any) error {
	_, err := queryNoted(tx, q, args...)
	return err
}

type span struct{ lo, hi int64 }

type missingText struct {
	seq     int64
	id      string
	created int64
}

type streamText struct {
	runs    []span
	missing []missingText
}

type roomText map[[2]string]*streamText

type textCache struct {
	mu    sync.Mutex
	rooms map[string]roomText
	gen   map[string]uint64
	reset uint64
}

type change struct {
	seq     int64
	reason  string
	id      string
	created int64
}

func (rt roomText) with(notes []textNote) roomText {
	by := map[[2]string]map[int64]change{}
	for _, n := range notes {
		k := [2]string{n.author, n.epoch}
		if by[k] == nil {
			by[k] = map[int64]change{}
		}
		by[k][n.seq] = change{n.seq, n.reason, n.id, n.created}
	}
	out := make(roomText, len(rt)+len(by))
	for k, st := range rt {
		out[k] = st
	}
	for k, m := range by {
		cs := make([]change, 0, len(m))
		for _, c := range m {
			cs = append(cs, c)
		}
		slices.SortFunc(cs, func(a, b change) int { return cmp.Compare(a.seq, b.seq) })
		var old streamText
		if st := rt[k]; st != nil {
			old = *st
		}
		st := &streamText{runs: mergeRuns(old.runs, cs), missing: mergeMissing(old.missing, cs)}
		if len(st.runs) == 0 {
			delete(out, k)
		} else {
			out[k] = st
		}
	}
	return out
}

func mergeRuns(runs []span, cs []change) []span {
	out := make([]span, 0, len(runs)+len(cs))
	push := func(lo, hi int64) {
		if n := len(out); n > 0 && out[n-1].hi+1 >= lo {
			out[n-1].hi = max(out[n-1].hi, hi)
			return
		}
		out = append(out, span{lo, hi})
	}
	j := 0
	for _, r := range runs {
		for ; j < len(cs) && cs[j].seq < r.lo; j++ {
			if cs[j].reason != ReasonLive {
				push(cs[j].seq, cs[j].seq)
			}
		}
		lo := r.lo
		for ; j < len(cs) && cs[j].seq <= r.hi; j++ {
			if cs[j].reason == ReasonLive {
				if lo < cs[j].seq {
					push(lo, cs[j].seq-1)
				}
				lo = cs[j].seq + 1
			}
		}
		if lo <= r.hi {
			push(lo, r.hi)
		}
	}
	for ; j < len(cs); j++ {
		if cs[j].reason != ReasonLive {
			push(cs[j].seq, cs[j].seq)
		}
	}
	return out
}

func mergeMissing(ms []missingText, cs []change) []missingText {
	out := make([]missingText, 0, len(ms))
	i := 0
	for _, c := range cs {
		for ; i < len(ms) && ms[i].seq < c.seq; i++ {
			out = append(out, ms[i])
		}
		if i < len(ms) && ms[i].seq == c.seq {
			i++
		}
		if c.reason == ReasonMissing {
			out = append(out, missingText{c.seq, c.id, c.created})
		}
	}
	return append(out, ms[i:]...)
}

func (c *textCache) committed(ts *txState) {
	by := map[string][]textNote{}
	for _, n := range ts.notes {
		by[n.room] = append(by[n.room], n)
	}
	if c.gen == nil {
		c.gen = map[string]uint64{}
	}
	for room := range ts.drop {
		c.gen[room]++
		delete(c.rooms, room)
	}
	for room, ns := range by {
		c.gen[room]++
		if rt := c.rooms[room]; rt != nil {
			c.rooms[room] = rt.with(ns)
		}
	}
}

func (c *textCache) dropped() {
	c.rooms = nil
	c.reset++
}

func loadText(tx *sql.Tx, room string) (roomText, error) {
	rows, err := tx.Query(`SELECT author, epoch, seq, id, reason, created FROM records WHERE room = ? AND reason != 'live'`, room)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ns []textNote
	for rows.Next() {
		n := textNote{room: room}
		if err := rows.Scan(&n.author, &n.epoch, &n.seq, &n.id, &n.reason, &n.created); err != nil {
			return nil, err
		}
		ns = append(ns, n)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return roomText{}.with(ns), nil
}

func (rd *Reader) roomTextFor(ts *txState, room string) (roomText, error) {
	var mine []textNote
	if ts.write {
		if ts.drop[room] {
			return nil, nil
		}
		for _, n := range ts.notes {
			if n.room == room {
				mine = append(mine, n)
			}
		}
	}
	c := &ts.s.texts
	c.mu.Lock()
	rt := c.rooms[room]
	gen, reset := c.gen[room], c.reset
	c.mu.Unlock()
	if rt == nil {
		var err error
		if rt, err = loadText(rd.tx, room); err != nil {
			return nil, err
		}
		if ts.s.summaryHook != nil {
			ts.s.summaryHook("summary:loaded")
		}
		if len(mine) > 0 {
			return rt, nil
		}

		c.mu.Lock()
		switch {
		case c.gen[room] != gen || c.reset != reset:
		case c.rooms[room] != nil:
			rt = c.rooms[room]
		default:
			if c.rooms == nil {
				c.rooms = map[string]roomText{}
			}
			c.rooms[room] = rt
		}
		c.mu.Unlock()
	}
	if len(mine) == 0 {
		return rt, nil
	}
	return rt.with(mine), nil
}

func (rd *Reader) Summary(room string, now time.Time) ([]StreamHeld, error) {
	ts := stateOf(rd.tx)
	if ts == nil {
		return rd.summaryScan(room, now)
	}
	if ts.s.summaryHook != nil {
		ts.s.summaryHook("summary:begin")
	}
	out, idx, err := rd.heldStreams(room)
	if err != nil {
		return nil, err
	}
	rt, err := rd.roomTextFor(ts, room)
	if err != nil {
		return nil, err
	}
	if rt == nil {
		return rd.summaryScan(room, now)
	}

	old := map[[2]string][]int64{}
	rows, err := rd.tx.Query(sqlLiveExpired, ms(now.Add(-Retention)), room)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var a, e, reason string
		var seq int64
		if err := rows.Scan(&a, &e, &seq, &reason); err != nil {
			rows.Close()
			return nil, err
		}
		if reason == ReasonLive {
			old[[2]string{a, e}] = append(old[[2]string{a, e}], seq)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if ts.s.summaryHook != nil {
		ts.s.summaryHook("summary:expiry")
	}
	for k, i := range idx {
		s := &out[i]
		st, extra := rt[k], old[k]
		if st == nil && len(extra) == 0 {
			continue
		}
		slices.Sort(extra)
		s.PastRetention = len(extra) > 0
		var runs []span
		var missing []missingText
		if st != nil {
			runs, missing = st.runs, st.missing
		}

		if n := sort.Search(len(runs), func(j int) bool { return runs[j].lo > s.Contig }); n < len(runs) {
			runs = runs[:n]
		}
		if len(runs) > 0 && runs[0].lo == 1 {
			s.Floor = min(runs[0].hi, s.Contig)
			runs = runs[1:]
		}
		s.NoBody = expandMerged(runs, extra, s.Contig)
		for _, m := range missing {
			if m.seq <= s.Contig && !TextExpired(fromMS(m.created), now) {
				s.Missing = append(s.Missing, m.seq)
				s.MissingIDs = append(s.MissingIDs, m.id)
			}
		}
	}
	return out, nil
}

func expandMerged(runs []span, extra []int64, contig int64) []int64 {
	var out []int64
	j := 0
	for _, r := range runs {
		for n := r.lo; n <= min(r.hi, contig); n++ {
			for ; j < len(extra) && extra[j] < n; j++ {
				out = append(out, extra[j])
			}
			out = append(out, n)
		}
	}
	return append(out, extra[j:]...)
}

const sqlLiveExpired = `SELECT author, epoch, seq, reason FROM records WHERE reason IN ('live', 'missing') AND created <= ?
	AND +room = ?`

func (rd *Reader) heldStreams(room string) ([]StreamHeld, map[[2]string]int, error) {
	rows, err := rd.tx.Query(`SELECT author, epoch, contig FROM streams WHERE room = ? AND contig > 0
		ORDER BY author, epoch`, room)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var out []StreamHeld
	idx := map[[2]string]int{}
	for rows.Next() {
		var s StreamHeld
		if err := rows.Scan(&s.Author, &s.Epoch, &s.Contig); err != nil {
			return nil, nil, err
		}
		idx[[2]string{s.Author, s.Epoch}] = len(out)
		out = append(out, s)
	}
	return out, idx, rows.Err()
}

func (rd *Reader) summaryScan(room string, now time.Time) ([]StreamHeld, error) {
	out, idx, err := rd.heldStreams(room)
	if err != nil {
		return nil, err
	}
	rows, err := rd.tx.Query(`SELECT author, epoch, seq, id, reason, created FROM records WHERE room = ?
		AND (reason != 'live' OR created <= ?) ORDER BY author, epoch, seq`, room, ms(now.Add(-Retention)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a, e, id, reason string
		var seq, created int64
		if err := rows.Scan(&a, &e, &seq, &id, &reason, &created); err != nil {
			return nil, err
		}
		i, ok := idx[[2]string{a, e}]
		if !ok {
			continue
		}
		s := &out[i]
		s.NoBody = append(s.NoBody, seq)
		if reason == ReasonLive {
			s.PastRetention = true
		}
		if reason == ReasonMissing && !TextExpired(fromMS(created), now) {
			s.Missing = append(s.Missing, seq)
			s.MissingIDs = append(s.MissingIDs, id)
		}
	}
	return out, rows.Err()
}
