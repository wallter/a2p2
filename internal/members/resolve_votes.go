package members

// The votes around a removal or a grant: who saw enough of them, and
// when the grant they reached became real.

import (
	"strings"
)

// seesEvent reports whether entry i had seen enough of a removal's votes
// to complete it.
func (g *graph) seesEvent(i int, ev *removalEvent) bool {
	var seen []int
	for _, v := range ev.votes {
		if g.anc[i].has(v) {
			seen = append(seen, v)
		}
	}
	if !ev.admin {
		return len(seen) == 1
	}
	return g.evQuorum(ev, seen, g.forkSeen(ev.forkKey, func(x int) bool { return g.anc[i].has(x) }))
}

// laterThan reports whether a removal happened after entry i: enough of
// its votes had seen i to complete it.
func (g *graph) laterThan(ev *removalEvent, i int) bool {
	var after []int
	for _, v := range ev.votes {
		if g.anc[v].has(i) {
			after = append(after, v)
		}
	}
	if !ev.admin {
		return len(after) == 1
	}
	return g.evQuorum(ev, after, g.forkSeen(ev.forkKey, func(x int) bool { return g.anc[x].has(i) }))
}

// grantReached reports whether admin vote v, with the other eligible votes
// made after seeing the same removals of the target, reached the
// threshold. A promotion later undone by a removal still had an effect.
func (g *graph) grantReached(v int, votes []int, eligible bitset, removals []*removalEvent) bool {
	seen := func(i int) string {
		var out []string
		for _, ev := range removals {
			if g.seesEvent(i, ev) {
				out = append(out, ev.key)
			}
		}
		return strings.Join(out, ",")
	}
	var group []int
	for _, w := range votes {
		if eligible.has(w) && g.seesEarlierRemovals(w, removals) && seen(w) == seen(v) {
			group = append(group, w)
		}
	}
	return g.quorum(group)
}

// seesEarlierRemovals reports whether entry i had seen every removal that
// is not itself later than i. A grant undone by a later removal still had
// an effect; one beaten by a concurrent removal did not.
func (g *graph) seesEarlierRemovals(i int, removals []*removalEvent) bool {
	for _, ev := range removals {
		if !g.seesEvent(i, ev) && !g.laterThan(ev, i) {
			return false
		}
	}
	return true
}

// genuine reports whether u's admin role, as entry i saw it, rests on
// grants that themselves had effect. Only removals of u that had taken
// effect in what i had seen matter here: a removal still waiting for a
// second admin when i was signed does not reach back and void i.
func (g *graph) genuine(in bitset, u, i, rootAuthor int, byKey map[string]*removalEvent, eligible bitset) bool {
	var seen []*removalEvent
	if s := g.past[i].removedBy[u]; s != "" {
		for _, k := range strings.Split(s, ",") {
			seen = append(seen, byKey[k])
		}
	}
	if u == rootAuthor && len(seen) == 0 {
		return true
	}
	var gs []int
	for _, x := range g.votesFor(in, kAdmin, u) {
		if !eligible.has(x) || !g.anc[i].has(x) {
			continue
		}
		ok := true
		for _, ev := range seen {
			ok = ok && ev != nil && g.seesEvent(x, ev)
		}
		if ok {
			gs = append(gs, x)
		}
	}
	return g.quorum(gs)
}
