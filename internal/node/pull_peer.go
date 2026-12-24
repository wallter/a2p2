package node

import (
	"context"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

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

		rf = &refusal{full: true, since: rf.since, mutes: rf.mutes}
		x.refused[key] = rf
	}
	return rf
}

func (x *Exchange) muted(room, peer string, own []string) bool {
	rf := x.refusalOf([2]string{room, peer}, own)
	return rf != nil && rf.muted
}

func (x *Exchange) NotMemberSince(room string) map[string]time.Time {
	x.mu.Lock()
	defer x.mu.Unlock()
	out := map[string]time.Time{}
	for key, rf := range x.refused {
		if key[0] == room && (rf.muted || rf.mutes > 0) {
			out[key[1]] = rf.since
		}
	}
	return out
}

func (x *Exchange) answered(ctx context.Context, room, peer string, gen int64, q *wire.PullRequest, err error) error {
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

	gone := x.book.RemoveNonmembers(func(n string) bool { return members[n] })
	r.mu.Unlock()
	x.book.SaveRemoved(gone)
}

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

type pageMemory struct {
	last    map[streamKey]int64
	blocked map[streamKey]bool
}

func (x *Exchange) blockedFor(room, peer string, q *wire.PullRequest) map[streamKey]bool {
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

func (x *Exchange) paged(room, peer string, q *wire.PullRequest, blocked map[streamKey]bool, items []pageItem) {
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

func detailC(d []wire.StreamDetail, epoch string) int64 {
	i, ok := slices.BinarySearchFunc(d, epoch, func(s wire.StreamDetail, e string) int {
		return compareStr(s.E, e)
	})
	if ok {
		return d[i].C
	}
	return 0
}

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

func (x *Exchange) setResume(room, peer, author string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if author == "" {
		delete(x.resume, [2]string{room, peer})
	} else {
		x.resume[[2]string{room, peer}] = author
	}
}

type carried struct {
	gen     int64
	sent    map[string]bool
	pending []offeredRecord
}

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
	delete(x.carries, k)
	if ok && c.gen == gen {
		return c
	}
	return carried{gen: gen, sent: map[string]bool{}}
}

func (x *Exchange) carry(room, peer string, run carried, capped bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if !capped {
		delete(x.carries, [2]string{room, peer})
	} else {
		x.carries[[2]string{room, peer}] = run
	}
}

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
		if len(cur) == wire.MaxDetailAuthors || size+n > budget {
			out, cur, size = append(out, cur), nil, 0
		}
		cur, size = append(cur, a), size+n
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out, tooLarge
}
