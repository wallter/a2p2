package members

// resolve: the state a causally closed subset of the graph means —
// membership, admin votes, removals and forks, read from each entry's
// past.

import (
	"math/bits"
	"sort"
	"strings"
)

// resolve computes the state of a causally closed subset in of the graph.
// With top it also returns the full State.
func (g *graph) resolve(in bitset, top bool) (*pstate, *State) {
	n := len(g.e)
	ps := &pstate{members: newBitset(len(g.names)), admins: newBitset(len(g.names)), removedBy: map[int]string{}, applied: newBitset(n)}
	var order []int
	for w, word := range in {
		for word != 0 {
			order = append(order, w*64+bits.TrailingZeros64(word))
			word &= word - 1
		}
	}
	if len(order) == 0 {
		return ps, &State{Effects: map[string]Effect{}, members: map[string]bool{}, admins: map[string]bool{}, removedBy: map[string]string{}}
	}
	ps.applied.set(0)
	rootAuthor := g.author[0]
	why := g.why
	saved := make([]string, len(order))
	for j, i := range order {
		saved[j] = why[i]
	}
	defer func() {
		for j, i := range order {
			why[i] = saved[j]
		}
	}()

	// Fork evidence: two different entries by one key at one position, in
	// one period of its membership, at least one signed while it was an
	// admin. It counts as that admin's vote for its own removal in that
	// period (rule 12). Whether an entry has seen it is a property of the
	// entry's own past: does that past hold such two entries.
	forks := map[string]map[int64][]forkEntry{}
	for _, i := range order[1:] {
		if !g.dup[i] {
			continue
		}
		ek := g.aek[i]
		if forks[ek] == nil {
			forks[ek] = map[int64][]forkEntry{}
		}
		forks[ek][g.e[i].Seq] = append(forks[ek][g.e[i].Seq], forkEntry{i, g.forkAdmin[i]})
	}
	forkQ := map[string]int64{} // the first position with evidence in the whole set
	for ek, at := range forks {
		for q, fs := range at {
			if len(fs) < 2 {
				delete(at, q)
			} else if qualifies(fs, func(int) bool { return true }) && (forkQ[ek] == 0 || q < forkQ[ek]) {
				forkQ[ek] = q
			}
		}
		if len(at) == 0 {
			delete(forks, ek)
		}
	}
	savedForks := g.forks
	g.forks = forks
	defer func() { g.forks = savedForks }()

	// Step 2. Removals. A removal counts if its author was an admin in what
	// it had seen; removals are never cancelled by later knowledge. Removing
	// an admin needs the threshold; so does removing a machine that was
	// made an admin concurrently, otherwise a key that had not seen the
	// promotion could remove the new admin alone.
	removals := map[int][]*removalEvent{}
	byKey := map[string]*removalEvent{}
	addEvent := func(ev *removalEvent) {
		removals[ev.target] = append(removals[ev.target], ev)
		byKey[ev.key] = ev
		for _, v := range ev.votes {
			ps.applied.set(v)
			// A removal seen in an entry's past as a plain member's may
			// count here as an admin's, when a concurrent promotion of the
			// target is in this set: the vote finds its event either way.
			if _, ok := byKey[g.e[v].ID]; !ok {
				byKey[g.e[v].ID] = ev
			}
		}
	}
	var removes []int
	for _, i := range g.removes {
		if in.has(i) {
			removes = append(removes, i)
		}
	}
	// A removal signed by a forked key at or after its fork, in the period
	// of the fork, has no effect once another admin has voted to remove
	// that key, unless some such vote had seen it take effect: the fork and
	// that vote remove the key (rule 12), and, as in rule 9, what no
	// remover had seen take effect does not stand.
	//
	// A removal of a forked key whose author's own admin role rests on
	// admin grants that key signed alone from the fork on (restsOnFork)
	// counts only within its branch: it is not a vote with the fork
	// evidence, nor with votes resting on another branch, so it has no
	// effect here. The branches cannot be told apart from the set, and the
	// key that signed both could make admins alone on either.
	branchBound := map[int]bool{}
	againstForker := map[string][]int{}
	for _, i := range removes {
		if q := forkQ[g.tek[i]]; q > 0 {
			if g.restsOnFork(i, q) {
				branchBound[i] = true
				why[i] = ReasonForkBranch
				continue
			}
			againstForker[g.tek[i]] = append(againstForker[g.tek[i]], i)
		}
	}
	forkedOut := func(i int) bool {
		ek := g.aek[i]
		if q := forkQ[ek]; q == 0 || g.e[i].Seq < q {
			return false
		}
		for _, w := range againstForker[ek] {
			if g.anc[w].has(i) && g.past[w].applied.has(i) {
				return false
			}
		}
		return len(againstForker[ek]) > 0
	}
	groups := map[string][]int{}
	var groupOrder []string
	for _, i := range removes {
		if branchBound[i] {
			continue
		}
		if forkedOut(i) {
			why[i] = ReasonFork
			continue
		}
		t := g.target[i]
		adminRemoval := g.past[i].admins.has(t)
		if !adminRemoval {
			var gs []int
			concurrent := false
			for _, x := range g.votesFor(in, kAdmin, t) {
				if !g.anc[x].has(i) {
					gs = append(gs, x)
					concurrent = concurrent || !g.anc[i].has(x)
				}
			}
			adminRemoval = concurrent && g.quorum(gs)
		}
		if !adminRemoval {
			addEvent(&removalEvent{key: g.e[i].ID, target: t, votes: []int{i}})
			continue
		}
		k := g.tek[i]
		if _, ok := groups[k]; !ok {
			groupOrder = append(groupOrder, k)
		}
		groups[k] = append(groups[k], i)
	}
	for _, k := range groupOrder {
		vs := groups[k]
		t := g.target[vs[0]]
		ev := &removalEvent{key: removalKey(k), target: t, admin: true, votes: vs, kept: map[int]bool{}, forkKey: k}
		if !g.evQuorum(ev, vs, forkQ[k] > 0) {
			for _, v := range vs {
				why[v] = ReasonNeedsSecond
			}
			continue
		}
		// Which of the target's entries stand: those that some remover had
		// seen take effect. So a removal, once complete, is closed: a later
		// vote had seen the entries it voided as void, and a concurrent
		// extra vote can only add to what stands. A grant vote still
		// waiting for a second admin in a remover's view does not stand
		// through that remover. An addition revived this way is one the
		// voter could have made itself. Where the entries that stand
		// include two at one position (a fork), neither branch from that
		// position on stands.
		atSeq := map[int64]int{}
		forkFrom := int64(0)
		for _, v := range vs {
			for _, x := range g.byAuthor[t] {
				if !g.anc[v].has(x) || !in.has(x) || !g.past[v].applied.has(x) {
					continue
				}
				ev.kept[x] = true
				q := g.e[x].Seq
				if other, ok := atSeq[q]; ok && other != x && (forkFrom == 0 || q < forkFrom) {
					forkFrom = q
				}
				atSeq[q] = x
			}
		}
		if forkFrom > 0 {
			for x := range ev.kept {
				if g.e[x].Seq >= forkFrom {
					delete(ev.kept, x)
				}
			}
		}
		addEvent(ev)
	}

	// Step 3. Forks: two different entries by one author at one position,
	// signed while it was an admin (a fork by a key that was not an admin
	// signs nothing with effect, so it changes nothing). A fork belongs to
	// the period of membership in which it was signed: forkQ, by author and
	// period.

	// Step 4. Grants (add, make admin), in causal order. A grant has effect
	// only if its author's admin role itself had effect, some remover had
	// seen it in every removal of its author, and its author has not forked
	// at or before it without a removal settling the fork.
	//
	// A grant by a removed admin has no effect if, for some removal of that
	// admin, no remover had seen it and it had not seen the removal. A
	// later removal whose removers have seen it does not revive it.
	eligible := newBitset(n)
	for _, i := range order[1:] {
		if !g.authed[i] || g.e[i].Kind == kRemove {
			continue
		}
		afterCut, keptByCut := false, false
		for _, ev := range removals[g.author[i]] {
			if !ev.admin {
				continue
			}
			if ev.kept[i] {
				keptByCut = true
			} else if !g.seesEvent(i, ev) {
				afterCut = true
			}
		}
		fq := forkQ[g.aek[i]]
		switch {
		case afterCut:
			why[i] = ReasonAfterCut
		case fq > 0 && g.e[i].Seq >= fq && !keptByCut:
			why[i] = ReasonFork
		case !g.genuine(in, g.author[i], i, rootAuthor, byKey, eligible):
			why[i] = ReasonAuthorVoid
		default:
			eligible.set(i)
		}
	}

	// Step 5. The result. A machine is a member if some grant of it had
	// seen every removal of it that took effect: a removal beats a
	// concurrent add, and an add made with knowledge of the removal
	// re-admits.
	seesAll := func(i, t int) bool {
		for _, ev := range removals[t] {
			if !g.seesEvent(i, ev) {
				return false
			}
		}
		return true
	}
	candidate := newBitset(len(g.names))
	candidate.set(rootAuthor)
	for _, i := range order[1:] {
		candidate.set(g.target[i])
	}
	for x := range g.names {
		if !candidate.has(x) {
			continue
		}
		admin := x == rootAuthor && len(removals[x]) == 0
		if !admin {
			var vs []int
			for _, v := range g.votesFor(in, kAdmin, x) {
				if eligible.has(v) && seesAll(v, x) {
					vs = append(vs, v)
				}
			}
			admin = g.quorum(vs)
		}
		member := admin
		for _, a := range g.votesFor(in, kAdd, x) {
			member = member || (eligible.has(a) && seesAll(a, x))
		}
		if admin {
			ps.admins.set(x)
			ps.nAdmins++
		}
		if member {
			ps.members.set(x)
		}
		if len(removals[x]) > 0 {
			var keys []string
			for _, ev := range removals[x] {
				keys = append(keys, ev.key)
			}
			sort.Strings(keys)
			ps.removedBy[x] = strings.Join(keys, ",")
		}
	}
	for _, i := range order[1:] {
		t := g.target[i]
		switch {
		case ps.applied.has(i):
		case !eligible.has(i):
			// reason already recorded
		case !g.seesEarlierRemovals(i, removals[t]):
			why[i] = ReasonRemovalWins
		case g.e[i].Kind == kAdmin && !g.grantReached(i, g.votesFor(in, kAdmin, t), eligible, removals[t]):
			why[i] = ReasonNeedsSecond
		default:
			ps.applied.set(i)
		}
	}
	if !top {
		return ps, nil
	}

	st := &State{Effects: map[string]Effect{}, members: map[string]bool{}, admins: map[string]bool{}, removedBy: map[string]string{}}
	for _, i := range order {
		if ps.applied.has(i) {
			st.Effects[g.e[i].ID] = Effect{Applied: true}
		} else {
			st.Effects[g.e[i].ID] = Effect{Reason: why[i]}
		}
	}
	for x, s := range g.names {
		if ps.members.has(x) {
			st.members[s] = true
		}
		if ps.admins.has(x) {
			st.admins[s] = true
		}
		if k := ps.removedBy[x]; k != "" {
			st.removedBy[s] = k
		}
		for _, ev := range removals[x] {
			set := map[string]bool{}
			for _, i := range g.byAuthor[x] {
				if !g.seesEvent(i, ev) {
					set[g.e[i].ID] = true
				}
			}
			if st.unseen == nil {
				st.unseen = map[string][]map[string]bool{}
			}
			st.unseen[s] = append(st.unseen[s], set)
		}
	}
	st.Members = sortedKeys(st.members)
	st.Admins = sortedKeys(st.admins)
	st.Permissions = map[string]Permission{}
	name := map[string]int{}
	for x, s := range g.names {
		name[s] = x
	}
	for _, s := range st.Members {
		x := name[s]
		if x == rootAuthor && len(removals[x]) == 0 {
			st.Permissions[s] = Permission{All: true}
			continue
		}
		var grants []string
		for _, gr := range g.votesFor(in, kAdd, x) {
			if ps.applied.has(gr) && seesAll(gr, x) {
				grants = append(grants, g.e[gr].ID)
			}
		}
		for _, gr := range g.votesFor(in, kAdmin, x) {
			if ps.applied.has(gr) && seesAll(gr, x) && !g.past[gr].members.has(x) {
				grants = append(grants, g.e[gr].ID)
			}
		}
		st.Permissions[s] = permissionOf(g.valid, grants)
	}
	admitted := map[string]bool{g.names[rootAuthor]: true}
	for _, i := range order[1:] {
		if k := g.e[i].Kind; (k == kAdd || k == kAdmin) && ps.applied.has(i) {
			admitted[g.e[i].Target] = true
		}
	}
	st.Admitted = sortedKeys(admitted)
	return ps, st
}
