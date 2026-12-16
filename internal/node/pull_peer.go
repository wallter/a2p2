package node

// What the exchange remembers of each peer between rounds: refusals, mutes, seen sums, carried records and pages.

import (
	"context"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// refusalOf is the refusal state for key, nil if none or no longer in
// force: a muted one ends when this machine's log heads are no longer
// what they were, or (hear) when a request from the peer, a current
// member, shows log heads other than those heard when it was muted. The
// one place the scheduler and the exchange both read.
func (x *Exchange) refusalOf(key [2]string, heads []string) *refusal {
	now := x.r.m.now()
	x.mu.Lock()
	defer x.mu.Unlock()
	rf := x.refused[key]
	switch {
	case rf != nil && rf.muted && !sameSet(rf.own, heads):
		delete(x.refused, key)
		return nil
	case rf != nil && rf.muted && !now.Before(rf.until):
		// The mute has run out: asked again with the whole log, and muted
		// for longer if refused that too.
		rf = &refusal{full: true, since: rf.since, mutes: rf.mutes}
		x.refused[key] = rf
	}
	return rf
}

// muted says whether peer refused this machine twice running for room
// and neither side's log heads have changed since (own: this machine's).
func (x *Exchange) muted(room, peer string, own []string) bool {
	rf := x.refusalOf([2]string{room, peer}, own)
	return rf != nil && rf.muted
}

// NotMemberSince lists the peers that refused this machine as not a member
// of room twice running (and so are not asked again until a log changes),
// each with when the first of those refusals came. Read-only: for the
// surfaces' "may have been removed" display.
func (x *Exchange) NotMemberSince(room string) map[string]time.Time {
	x.mu.Lock()
	defer x.mu.Unlock()
	out := map[string]time.Time{}
	for key, rf := range x.refused {
		if key[0] == room && (rf.muted || rf.mutes > 0) { // and while asked again after a mute
			out[key[1]] = rf.since
		}
	}
	return out
}

// answered records how the peer answered request q (4.4): any not_member
// forgets what was observed of the peer's log; the first, the next
// request sends the accepted log from the start; refused that too, the
// requests after carry neither entries nor offers. A success clears it.
func (x *Exchange) answered(ctx context.Context, room, peer string, gen int64, q *PullRequest, err error) error {
	key := [2]string{room, peer}
	x.mu.Lock()
	switch rf := x.refused[key]; {
	case err == nil:
		delete(x.refused, key)
	case !isNotMember(err):
	case rf == nil:
		x.refused[key] = &refusal{full: true, since: x.r.m.now()}
	case rf.full:
		n := rf.mutes + 1
		x.refused[key] = &refusal{muted: true, own: q.Log.Heads, heard: x.heard[key], since: rf.since,
			until: x.r.m.now().Add(muteFor(n)), mutes: n}
	}
	x.mu.Unlock()
	if !isNotMember(err) {
		return nil
	}
	_, ferr := x.r.m.st.Exchange(ctx, room, gen, func(tx *store.Tx) error { return tx.ForgetLog(room, peer) })
	return ferr
}

// hear records the log heads of a request from peer; when they change,
// the evidence it could not list is sent again; and if peer is a current
// member that this machine muted with other heads heard, it is muted no
// longer and the room's loops are woken to pull from it again.
func (x *Exchange) hear(room, peer string, heads []string, member bool) {
	x.mu.Lock()
	key := [2]string{room, peer}
	if !sameSet(x.heard[key], heads) {
		delete(x.evidence, key)
	}
	x.heard[key] = slices.Clone(heads)
	wake := false
	if rf := x.refused[key]; member && rf != nil && rf.muted && !sameSet(rf.heard, heads) {
		delete(x.refused, key)
		wake = true
	}
	x.mu.Unlock()
	if wake {
		x.r.m.wakes.touch(room)
	}
}

// keepBook drops from the address book every node that is not a member
// of a room held here.
func (x *Exchange) keepBook() {
	if x.book == nil {
		return
	}
	r := x.r
	r.mu.Lock()
	members := map[string]bool{}
	for _, rl := range r.rooms {
		for _, n := range rl.st.Members {
			members[n] = true
		}
	}
	// A join may install its admin's address as soon as membership
	// changes. Never drop it using an older snapshot of the rooms.
	gone := x.book.removeNonmembers(func(n string) bool { return members[n] })
	r.mu.Unlock()
	x.book.saveRemoved(gone)
}

// evidenceFor is the server's evidence filter for peer: evidence the peer
// could hold unlisted goes once (record: what passes is noted as sent).
func (x *Exchange) evidenceFor(room, peer string, record bool) func(string, bool) bool {
	key := [2]string{room, peer}
	return func(id string, unlisted bool) bool {
		if !unlisted {
			return true
		}
		x.mu.Lock()
		defer x.mu.Unlock()
		if x.evidence[key][id] {
			return false
		}
		if record {
			if x.evidence[key] == nil {
				x.evidence[key] = map[string]bool{}
			}
			x.evidence[key][id] = true
		}
		return true
	}
}

// pageMemory is, for one peer's continuation, the streams of the last
// page with the peer's position in each when it was built, and the
// streams found blocked at the peer: sent its next record, the peer's
// position did not move.
type pageMemory struct {
	last    map[streamKey]int64
	blocked map[streamKey]bool
}

// blockedFor is the streams to leave out of the page for continuing
// request q from peer.
func (x *Exchange) blockedFor(room, peer string, q *PullRequest) map[streamKey]bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	out := map[streamKey]bool{}
	m := x.pages[[2]string{room, peer}]
	if m == nil {
		return out
	}
	for k := range m.blocked {
		out[k] = true
	}
	for k, c := range m.last {
		if detailC(q.Detail[k.author], k.epoch) == c {
			out[k] = true
		}
	}
	return out
}

// paged notes the page released to peer for q: its streams, and those
// left out as blocked; an opening request forgets both.
func (x *Exchange) paged(room, peer string, q *PullRequest, blocked map[streamKey]bool, items []pageItem) {
	x.mu.Lock()
	defer x.mu.Unlock()
	key := [2]string{room, peer}
	if q.Sum != "" {
		delete(x.pages, key)
		return
	}
	m := &pageMemory{last: map[streamKey]int64{}, blocked: blocked}
	for _, it := range items {
		k := it.r.stream()
		if c := detailC(q.Detail[k.author], k.epoch); it.r.f.Seq > c {
			m.last[k] = c
		}
	}
	x.pages[key] = m
}

// Both checked peer detail and local summaries are ordered by epoch.
func detailC(d []store.StreamDetail, epoch string) int64 {
	i, ok := slices.BinarySearchFunc(d, epoch, func(s store.StreamDetail, e string) int {
		return compareStr(s.E, e)
	})
	if ok {
		return d[i].C
	}
	return 0
}

// seenOf is seen for key in the room's generation gen, if still in force.
func (x *Exchange) seenOf(key [2]string, gen int64) (seenSums, bool) {
	now := x.r.m.now()
	x.mu.Lock()
	defer x.mu.Unlock()
	s, ok := x.seen[key]
	if ok && (s.gen != gen || !now.Before(s.at.Add(seenFor)) || now.Before(s.at)) {
		delete(x.seen, key)
		return seenSums{}, false
	}
	return s, ok
}

func (x *Exchange) setSeen(key [2]string, s *seenSums) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if s == nil {
		delete(x.seen, key)
	} else {
		x.seen[key] = *s
	}
}

// setResume records where the detail of the next exchange with peer
// starts ("" from the first author).
func (x *Exchange) setResume(room, peer, author string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if author == "" {
		delete(x.resume, [2]string{room, peer})
	} else {
		x.resume[[2]string{room, peer}] = author
	}
}

// carried is what a run of exchanges with peer cut by the cap has sent it
// so far (a new map when none is under way for this generation).
type carried struct {
	gen     int64
	sent    map[string]bool
	pending []offeredRecord // first offers awaiting a new observation
}

// retryAfterRestore runs before the first offer of a round, including
// after a request cap. Only a shorter stream can justify a retry. Keep
// waiting if the peer supplied a digest but no detail for this author.
func (run *carried) retryAfterRestore(base map[string]store.Observation) {
	rest := run.pending[:0]
	for _, rec := range run.pending {
		d := base[rec.stream.author].Detail
		if d == nil {
			rest = append(rest, rec)
		} else if detailC(d, rec.stream.epoch) < rec.before {
			run.sent[rec.id] = false
		}
	}
	clear(run.pending[len(rest):])
	run.pending = rest
}

func (x *Exchange) carried(room, peer string, gen int64) carried {
	x.mu.Lock()
	defer x.mu.Unlock()
	k := [2]string{room, peer}
	c, ok := x.carries[k]
	delete(x.carries, k) // the exchange owns it now
	if ok && c.gen == gen {
		return c
	}
	return carried{gen: gen, sent: map[string]bool{}}
}

// carry keeps the run for the next exchange with peer if it was capped.
func (x *Exchange) carry(room, peer string, run carried, capped bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if !capped {
		delete(x.carries, [2]string{room, peer})
	} else {
		x.carries[[2]string{room, peer}] = run
	}
}

// resumed is differ, sorted, turned to start at the author an exchange
// that ended Capped was taking, so a difference that persists early in the
// order cannot keep later authors from their turn.
// It is returned in two parts, each sorted (from there, then before it),
// to be packed apart: the server answers a chunk's detail in sorted
// order, and the round reads a cut answer by that order.
func (x *Exchange) resumed(room, peer string, differ []string) (from, before []string) {
	x.mu.Lock()
	at := x.resume[[2]string{room, peer}]
	x.mu.Unlock()
	if at == "" {
		return differ, nil
	}
	i, _ := slices.BinarySearch(differ, at)
	return differ[i:], differ[:i]
}

// chunks packs differ into detail requests of at most MaxDetailAuthors
// authors whose detail fits in one request beside a request of size base;
// an author whose detail alone does not fit is left out (too_large, 4.3).
func chunks(own summary, base int, differ []string) (out [][]string, tooLarge []string) {
	budget := maxRequestBytes - base - 4*wireMargin
	var cur []string
	size := 0
	for _, a := range differ {
		n := jsonSize(own.detailOf(a)) + len(a) + 4
		if n > budget {
			tooLarge = append(tooLarge, a)
			continue
		}
		if len(cur) == MaxDetailAuthors || size+n > budget {
			out, cur, size = append(out, cur), nil, 0
		}
		cur, size = append(cur, a), size+n
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out, tooLarge
}
