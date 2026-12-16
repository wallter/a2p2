package members

// The graph of a room's entries: their causal order and the state of
// each one's past, computed once, in that order.

import (
	"math/bits"
	"sort"
	"strconv"
	"strings"
)

// How the resolver is built. Every rule judges an entry against the state
// of its causal past, so the resolver needs the state of every entry's
// past, and those states are resolutions too. Entries are numbered once in
// causal order (by number of ancestors, then id); an entry's ancestors are
// a bitset over that numbering, and the state of each past is computed
// once, in that order, keeping only what later rules read from it. What an
// entry's past says (was its author an admin, the threshold it saw, the
// period of membership of its author and target) is computed once from
// that state.

type bitset []uint64

func newBitset(n int) bitset    { return make(bitset, (n+63)>>6) }
func (b bitset) has(i int) bool { return b[i>>6]>>(uint(i)&63)&1 != 0 }
func (b bitset) set(i int)      { b[i>>6] |= 1 << (uint(i) & 63) }
func (b bitset) clear(i int)    { b[i>>6] &^= 1 << (uint(i) & 63) }
func (b bitset) union(c bitset) {
	for i := range c {
		b[i] |= c[i]
	}
}
func (b bitset) count() (n int) {
	for _, w := range b {
		n += bits.OnesCount64(w)
	}
	return n
}

// pstate is what the rules read from the state of an entry's past.
type pstate struct {
	members, admins bitset // by name
	nAdmins         int
	removedBy       map[int]string // by name: the keys of its removals
	applied         bitset         // by entry: had effect
}

type graph struct {
	rules ruleSet
	valid map[string]entry
	e     []entry // in causal order
	anc   []bitset
	names []string
	// by entry
	author, target []int
	dup            []bool // its author signed another entry at its position
	past           []*pstate
	thr            []int
	authed         []bool
	why            []string // its reason in the resolution under way
	aek, tek       []string // author or target, and its period in this past
	forkAdmin      []bool
	// by name
	byAuthor     [][]int
	adds, promos [][]int // authed entries
	removes      []int   // authed removals
	forks        map[string]map[int64][]forkEntry
	bound        map[[2]int64]bool // restsOnFork, by removal and fork position
	nested       int               // resolves restsOnFork ran, for the cost test
}

// forkEntry is one entry at a position where its author signed more than
// one entry, and whether its author was an admin in its past.
type forkEntry struct {
	i     int
	admin bool
}

// removalEvent is one removal that took effect: a single entry for a
// machine that is not an admin, or the matching votes that removed an
// admin. An entry has seen the event once it has seen enough of its votes
// to complete it, so a late extra vote changes nothing.
type removalEvent struct {
	key    string // stable: the same in every set that contains the event
	target int
	admin  bool
	votes  []int
	kept   map[int]bool // the target's entries that stand: those a voter had seen
	// forkKey names the target and the period this removal ends: fork
	// evidence by the target in that period counts as its own vote, from
	// any entry whose past holds it.
	forkKey string
}

func newGraph(r ruleSet, valid map[string]entry) *graph {
	g := &graph{rules: r, valid: valid, bound: map[[2]int64]bool{}}
	ids := sortedKeys(valid)
	n := len(ids)
	// A first numbering in any causal order, to count ancestors.
	tmp := map[string]int{}
	var topo []string
	var visit func(id string)
	visit = func(id string) {
		if _, ok := tmp[id]; ok {
			return
		}
		tmp[id] = -1
		for _, p := range valid[id].Parents {
			visit(p)
		}
		tmp[id] = len(topo)
		topo = append(topo, id)
	}
	for _, id := range ids {
		visit(id)
	}
	count := map[string]int{}
	{
		anc := make([]bitset, n)
		for i, id := range topo {
			anc[i] = newBitset(n)
			for _, p := range valid[id].Parents {
				anc[i].union(anc[tmp[p]])
				anc[i].set(tmp[p])
			}
			count[id] = anc[i].count()
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		if a, b := count[ids[i]], count[ids[j]]; a != b {
			return a < b
		}
		return ids[i] < ids[j]
	})
	idx := map[string]int{}
	name := map[string]int{}
	nameOf := func(s string) int {
		if k, ok := name[s]; ok {
			return k
		}
		name[s] = len(g.names)
		g.names = append(g.names, s)
		return name[s]
	}
	positions := map[string]int{}
	g.e = make([]entry, n)
	g.anc = make([]bitset, n)
	g.author, g.target = make([]int, n), make([]int, n)
	for i, id := range ids {
		e := valid[id]
		idx[id] = i
		g.e[i] = e
		g.anc[i] = newBitset(n)
		for _, p := range e.Parents {
			g.anc[i].union(g.anc[idx[p]])
			g.anc[i].set(idx[p])
		}
		g.author[i], g.target[i] = nameOf(e.Author), nameOf(e.Target)
		positions[position(e)]++
	}
	g.dup = make([]bool, n)
	for i, e := range g.e {
		g.dup[i] = positions[position(e)] > 1
	}
	m := len(g.names)
	g.byAuthor, g.adds, g.promos = make([][]int, m), make([][]int, m), make([][]int, m)
	for i := range g.e {
		g.byAuthor[g.author[i]] = append(g.byAuthor[g.author[i]], i)
	}
	g.past, g.thr, g.authed, g.why = make([]*pstate, n), make([]int, n), make([]bool, n), make([]string, n)
	g.aek, g.tek, g.forkAdmin = make([]string, n), make([]string, n), make([]bool, n)
	byParents := map[string]*pstate{}
	for i, e := range g.e {
		ps := make([]int, len(e.Parents))
		for j, p := range e.Parents {
			ps[j] = idx[p]
		}
		sort.Ints(ps)
		var kb strings.Builder
		for _, p := range ps {
			kb.WriteString(strconv.Itoa(p))
			kb.WriteByte(',')
		}
		k := kb.String()
		p, ok := byParents[k]
		if !ok {
			p, _ = g.resolve(g.anc[i], false)
			byParents[k] = p
		}
		g.past[i] = p
		if i > 0 {
			g.judge(i)
		}
	}
	return g
}

// judge applies step 1 to entry i: was its author an admin in what it had
// seen, and did the change make sense there?
func (g *graph) judge(i int) {
	p, e, a, t := g.past[i], g.e[i], g.author[i], g.target[i]
	g.thr[i] = 2
	if p.nAdmins <= 1 {
		g.thr[i] = 1
	}
	g.aek[i] = e.Author + "\x00" + p.removedBy[a]
	g.tek[i] = e.Target + "\x00" + p.removedBy[t]
	g.forkAdmin[i] = p.admins.has(a)
	switch {
	case !p.admins.has(a):
		g.why[i] = ReasonNotAdmin
	case e.Kind == kAdd && p.members.has(t):
		g.why[i] = ReasonAlreadyMember
	case e.Kind == kAdmin && p.admins.has(t):
		g.why[i] = ReasonAlreadyAdmin
	case e.Kind == kRemove && !p.members.has(t):
		g.why[i] = ReasonNotMember
	case e.Kind == kRemove && e.Target == e.Author:
		g.why[i] = ReasonSelfVote
	default:
		g.authed[i] = true
		switch e.Kind {
		case kAdd:
			g.adds[t] = append(g.adds[t], i)
		case kAdmin:
			g.promos[t] = append(g.promos[t], i)
		case kRemove:
			g.removes = append(g.removes, i)
		}
	}
}

// top resolves the whole set.
func (g *graph) top() *State {
	all := newBitset(len(g.e))
	for i := range g.e {
		all.set(i)
	}
	_, st := g.resolve(all, true)
	return st
}

// votesFor returns the authed votes in the set for a change.
func (g *graph) votesFor(in bitset, kind entryKind, t int) []int {
	all := g.promos[t]
	if kind == kAdd {
		all = g.adds[t]
	}
	for j, x := range all {
		if !in.has(x) {
			out := append([]int(nil), all[:j]...)
			for _, y := range all[j+1:] {
				if in.has(y) {
					out = append(out, y)
				}
			}
			return out
		}
	}
	return all
}

// quorum reports whether votes come from enough distinct admins. Each vote
// carries the threshold its author saw; the lowest one applies, so a vote
// made while its author was the only admin stands alone.
func (g *graph) quorum(votes []int) bool { return g.evQuorum(nil, votes, false) }

// evQuorum is quorum for a removal's votes, counting the target's fork
// evidence as its vote when withEvidence is set. At least one real vote is
// needed: evidence alone never removes anyone.
func (g *graph) evQuorum(ev *removalEvent, votes []int, withEvidence bool) bool {
	if len(votes) == 0 {
		return false
	}
	var authors [2]int
	n, need := 0, 2
	add := func(a int) {
		if n < 2 && (n == 0 || authors[0] != a) {
			authors[n] = a
			n++
		}
	}
	for _, v := range votes {
		add(g.author[v])
		if g.thr[v] < need {
			need = g.thr[v]
		}
	}
	if withEvidence {
		add(ev.target)
	}
	return n >= need
}

// qualifies reports whether the picked entries of one position are fork
// evidence: two or more, at least one signed by an admin.
func qualifies(fs []forkEntry, pick func(int) bool) bool {
	n, admin := 0, false
	for _, f := range fs {
		if pick(f.i) {
			n++
			admin = admin || f.admin
		}
	}
	return n >= 2 && admin
}

// forkSeen reports whether the entries pick selects hold fork evidence for
// key ek (author and period) at some position.
func (g *graph) forkSeen(ek string, pick func(int) bool) bool {
	for _, fs := range g.forks[ek] {
		if qualifies(fs, pick) {
			return true
		}
	}
	return false
}

// restsOnFork reports whether the author of removal i was an admin in
// its past only through admin grants its target signed alone (as the only
// admin) at or after position q, in the period the removal ends: without
// those grants and everything that had seen them, the author would not be
// an admin there. Only such a grant lets one key make admins on a branch
// of its own; a role that also needed another admin's grant is not bound.
func (g *graph) restsOnFork(i int, q int64) bool {
	key := [2]int64{int64(i), q}
	if b, ok := g.bound[key]; ok {
		return b
	}
	// The grants in question are few: the target's own entries in i's past.
	// Without one, nothing is dropped and the author's role stands.
	t, k := g.target[i], g.tek[i]
	var lone []int // ascending, as byAuthor is
	for _, x := range g.byAuthor[t] {
		if x >= i {
			break
		}
		if g.anc[i].has(x) && g.aek[x] == k && g.e[x].Seq >= q && g.e[x].Kind == kAdmin && g.authed[x] && g.thr[x] == 1 {
			lone = append(lone, x)
		}
	}
	if len(lone) == 0 {
		g.bound[key] = false
		return false
	}
	// Drop the lone grants and everything that had seen one. Entries are
	// numbered in causal order, so none before the first grant had.
	rest := append(bitset(nil), g.anc[i]...)
	for y := lone[0]; y < i; y++ {
		if !rest.has(y) {
			continue
		}
		for _, x := range lone {
			if y == x || g.anc[y].has(x) {
				rest.clear(y)
				break
			}
		}
	}
	g.nested++
	p, _ := g.resolve(rest, false)
	b := !p.admins.has(g.author[i])
	g.bound[key] = b
	return b
}
