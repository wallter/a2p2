package members

import (
	"strings"
)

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

func (g *graph) seesEarlierRemovals(i int, removals []*removalEvent) bool {
	for _, ev := range removals {
		if !g.seesEvent(i, ev) && !g.laterThan(ev, i) {
			return false
		}
	}
	return true
}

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
