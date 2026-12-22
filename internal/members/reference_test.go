package members

import (
	"crypto/sha512"
	"encoding/hex"
	"reflect"
	"sort"
	"strings"
)

func (r ruleSet) refResolveRoom(root string, entries []entry) State {
	return r.refResolveShared(entries, map[string]*State{}, root)
}

func (r ruleSet) refResolveShared(entries []entry, memo map[string]*State, root string) State {
	effects := map[string]Effect{}
	valid := validate(entries, effects, root, r.idOf)
	rs := &refResolver{rules: r, e: valid, anc: map[string]map[string]bool{}, memo: memo}
	for id := range valid {
		rs.ancestors(id)
	}
	st := rs.resolve(sortedKeys(valid))
	out := *st
	out.Effects = effects
	for id, ef := range st.Effects {
		out.Effects[id] = ef
	}
	return out
}

type refForkEntry struct {
	id    string
	admin bool
}

func refQualifies(fs []refForkEntry, pick func(string) bool) bool {
	n, admin := 0, false
	for _, f := range fs {
		if pick(f.id) {
			n++
			admin = admin || f.admin
		}
	}
	return n >= 2 && admin
}

func (rs *refResolver) forkSeen(ek string, pick func(string) bool) bool {
	for _, fs := range rs.forks[ek] {
		if refQualifies(fs, pick) {
			return true
		}
	}
	return false
}

type refResolver struct {
	forks map[string]map[int64][]refForkEntry
	rules ruleSet
	e     map[string]entry
	anc   map[string]map[string]bool
	memo  map[string]*State
}

func (rs *refResolver) ancestors(id string) map[string]bool {
	if a, ok := rs.anc[id]; ok {
		return a
	}
	a := map[string]bool{}
	for _, p := range rs.e[id].Parents {
		a[p] = true
		for q := range rs.ancestors(p) {
			a[q] = true
		}
	}
	rs.anc[id] = a
	return a
}

func refQuorum(rs *refResolver, votes []string, thr map[string]int) bool {
	if len(votes) == 0 {
		return false
	}
	authors := map[string]bool{}
	need := 2
	for _, v := range votes {
		authors[rs.e[v].Author] = true
		if thr[v] < need {
			need = thr[v]
		}
	}
	return len(authors) >= need
}

func refEvQuorum(rs *refResolver, ev *refRemovalEvent, votes []string, thr map[string]int, withEvidence bool) bool {
	if len(votes) == 0 {
		return false
	}
	authors := map[string]bool{}
	need := 2
	for _, v := range votes {
		authors[rs.e[v].Author] = true
		if thr[v] < need {
			need = thr[v]
		}
	}
	if withEvidence {
		authors[ev.target] = true
	}
	return len(authors) >= need
}

type refRemovalEvent struct {
	key    string
	target string
	admin  bool
	votes  []string
	kept   map[string]bool

	forkKey string
}

func (rs *refResolver) resolve(ids []string) *State {
	key := strings.Join(ids, ",")
	if s, ok := rs.memo[key]; ok {
		return s
	}
	in := map[string]bool{}
	for _, id := range ids {
		in[id] = true
	}
	order := append([]string(nil), ids...)
	sort.Slice(order, func(i, j int) bool {
		a, b := len(rs.anc[order[i]]), len(rs.anc[order[j]])
		if a != b {
			return a < b
		}
		return order[i] < order[j]
	})
	st := &State{Effects: map[string]Effect{}, members: map[string]bool{}, admins: map[string]bool{}, removedBy: map[string]string{}}
	rs.memo[key] = st
	if len(order) == 0 {
		return st
	}
	root := rs.e[order[0]]
	st.Effects[root.ID] = Effect{Applied: true}

	prefix := map[string]*State{}
	thr := map[string]int{}
	authed := map[string]bool{}
	for _, id := range order[1:] {
		e := rs.e[id]
		p := rs.resolve(sortedKeys(rs.anc[id]))
		prefix[id] = p
		thr[id] = 2
		if len(p.admins) <= 1 {
			thr[id] = 1
		}
		switch {
		case !p.admins[e.Author]:
			st.Effects[id] = Effect{Reason: ReasonNotAdmin}
		case e.Kind == kAdd && p.members[e.Target]:
			st.Effects[id] = Effect{Reason: ReasonAlreadyMember}
		case e.Kind == kAdmin && p.admins[e.Target]:
			st.Effects[id] = Effect{Reason: ReasonAlreadyAdmin}
		case e.Kind == kRemove && !p.members[e.Target]:
			st.Effects[id] = Effect{Reason: ReasonNotMember}
		case e.Kind == kRemove && e.Target == e.Author:
			st.Effects[id] = Effect{Reason: ReasonSelfVote}
		default:
			authed[id] = true
		}
	}

	forks := map[string]map[int64][]refForkEntry{}
	for _, id := range order[1:] {
		e := rs.e[id]
		ek := e.Author + "\x00" + prefix[id].removedBy[e.Author]
		if forks[ek] == nil {
			forks[ek] = map[int64][]refForkEntry{}
		}
		forks[ek][e.Seq] = append(forks[ek][e.Seq], refForkEntry{id, prefix[id].admins[e.Author]})
	}
	for ek, at := range forks {
		for q, fs := range at {
			if len(fs) < 2 {
				delete(at, q)
			}
		}
		if len(at) == 0 {
			delete(forks, ek)
		}
	}
	saved := rs.forks
	rs.forks = forks
	defer func() { rs.forks = saved }()

	forkFrom := func(ek string) int64 {
		var first int64
		for q, fs := range forks[ek] {
			if refQualifies(fs, func(string) bool { return true }) && (first == 0 || q < first) {
				first = q
			}
		}
		return first
	}
	byChange := map[string][]string{}
	for _, id := range order {
		if e := rs.e[id]; authed[id] {
			k := string(e.Kind) + "\x00" + e.Target
			byChange[k] = append(byChange[k], id)
		}
	}
	votesFor := func(kind entryKind, target string) []string { return byChange[string(kind)+"\x00"+target] }

	applied := map[string]bool{}
	removals := map[string][]*refRemovalEvent{}
	byKey := map[string]*refRemovalEvent{}
	addEvent := func(ev *refRemovalEvent) {
		removals[ev.target] = append(removals[ev.target], ev)
		byKey[ev.key] = ev
		for _, v := range ev.votes {
			applied[v] = true

			if _, ok := byKey[v]; !ok {
				byKey[v] = ev
			}
		}
	}

	branchBound := map[string]bool{}
	againstForker := map[string][]string{}
	for _, id := range order[1:] {
		if e := rs.e[id]; authed[id] && e.Kind == kRemove {
			ek := e.Target + "\x00" + prefix[id].removedBy[e.Target]
			if q := forkFrom(ek); q > 0 {
				if rs.restsOnFork(id, ek, q, thr, authed) {
					branchBound[id] = true
					st.Effects[id] = Effect{Reason: ReasonForkBranch}
					continue
				}
				againstForker[ek] = append(againstForker[ek], id)
			}
		}
	}
	forkedOut := func(id string) bool {
		e := rs.e[id]
		ek := e.Author + "\x00" + prefix[id].removedBy[e.Author]
		if q := forkFrom(ek); q == 0 || e.Seq < q {
			return false
		}
		for _, w := range againstForker[ek] {
			if rs.anc[w][id] && prefix[w].Effects[id].Applied {
				return false
			}
		}
		return len(againstForker[ek]) > 0
	}
	groups := map[string][]string{}
	var groupOrder []string
	for _, id := range order[1:] {
		e := rs.e[id]
		if !authed[id] || e.Kind != kRemove || branchBound[id] {
			continue
		}
		if forkedOut(id) {
			st.Effects[id] = Effect{Reason: ReasonFork}
			continue
		}
		adminRemoval := prefix[id].admins[e.Target]
		if !adminRemoval {
			var gs []string
			concurrent := false
			for _, g := range votesFor(kAdmin, e.Target) {
				if !rs.anc[g][id] {
					gs = append(gs, g)
					concurrent = concurrent || !rs.anc[id][g]
				}
			}
			adminRemoval = concurrent && refQuorum(rs, gs, thr)
		}
		if !adminRemoval {
			addEvent(&refRemovalEvent{key: id, target: e.Target, votes: []string{id}})
			continue
		}
		k := e.Target + "\x00" + prefix[id].removedBy[e.Target]
		if _, ok := groups[k]; !ok {
			groupOrder = append(groupOrder, k)
		}
		groups[k] = append(groups[k], id)
	}
	for _, k := range groupOrder {
		vs := groups[k]
		target := rs.e[vs[0]].Target
		sum := sha512.Sum384([]byte(k))
		ev := &refRemovalEvent{key: "r" + hex.EncodeToString(sum[:32]), target: target, admin: true, votes: vs, kept: map[string]bool{}, forkKey: k}
		if !refEvQuorum(rs, ev, vs, thr, forkFrom(k) > 0) {
			for _, v := range vs {
				st.Effects[v] = Effect{Reason: ReasonNeedsSecond}
			}
			continue
		}

		atSeq := map[int64]string{}
		forkFrom := int64(0)
		for _, v := range vs {
			for x := range rs.anc[v] {
				if rs.e[x].Author != target || !in[x] || !prefix[v].Effects[x].Applied {
					continue
				}
				ev.kept[x] = true
				q := rs.e[x].Seq
				if other, ok := atSeq[q]; ok && other != x && (forkFrom == 0 || q < forkFrom) {
					forkFrom = q
				}
				atSeq[q] = x
			}
		}
		if forkFrom > 0 {
			for x := range ev.kept {
				if rs.e[x].Seq >= forkFrom {
					delete(ev.kept, x)
				}
			}
		}
		addEvent(ev)
	}

	forkAt := map[string]int64{}
	for ek := range forks {
		if q := forkFrom(ek); q > 0 {
			forkAt[ek] = q
		}
	}

	eligible := map[string]bool{}
	for _, id := range order[1:] {
		e := rs.e[id]
		if !authed[id] || e.Kind == kRemove {
			continue
		}
		period := prefix[id].removedBy[e.Author]
		afterCut, keptByCut := false, false
		for _, ev := range removals[e.Author] {
			if !ev.admin {
				continue
			}
			if ev.kept[id] {
				keptByCut = true
			} else if !rs.seesEvent(id, ev, thr) {
				afterCut = true
			}
		}
		fq, forked := forkAt[e.Author+"\x00"+period]
		switch {
		case afterCut:
			st.Effects[id] = Effect{Reason: ReasonAfterCut}
		case forked && e.Seq >= fq && !keptByCut:
			st.Effects[id] = Effect{Reason: ReasonFork}
		case !rs.genuine(e.Author, id, root, prefix[id], byKey, eligible, thr, votesFor):
			st.Effects[id] = Effect{Reason: ReasonAuthorVoid}
		default:
			eligible[id] = true
		}
	}

	seesAll := func(id, target string) bool {
		for _, ev := range removals[target] {
			if !rs.seesEvent(id, ev, thr) {
				return false
			}
		}
		return true
	}
	adminVotes := func(target string) []string {
		var vs []string
		for _, v := range votesFor(kAdmin, target) {
			if eligible[v] && seesAll(v, target) {
				vs = append(vs, v)
			}
		}
		return vs
	}
	candidates := map[string]bool{root.Author: true}
	for _, id := range order[1:] {
		candidates[rs.e[id].Target] = true
	}
	for x := range candidates {
		admin := (x == root.Author && len(removals[x]) == 0) || refQuorum(rs, adminVotes(x), thr)
		member := admin
		for _, a := range votesFor(kAdd, x) {
			member = member || (eligible[a] && seesAll(a, x))
		}
		if admin {
			st.admins[x] = true
		}
		if member {
			st.members[x] = true
		}
		if len(removals[x]) > 0 {
			var keys []string
			for _, ev := range removals[x] {
				keys = append(keys, ev.key)
			}
			sort.Strings(keys)
			st.removedBy[x] = strings.Join(keys, ",")
		}
	}
	for _, id := range order[1:] {
		e := rs.e[id]
		switch {
		case applied[id]:
			st.Effects[id] = Effect{Applied: true}
		case !eligible[id]:

		case !rs.seesEarlierRemovals(id, removals[e.Target], thr):
			st.Effects[id] = Effect{Reason: ReasonRemovalWins}
		case e.Kind == kAdmin && !rs.grantReached(id, votesFor(kAdmin, e.Target), eligible, removals[e.Target], thr):
			st.Effects[id] = Effect{Reason: ReasonNeedsSecond}
		default:
			st.Effects[id] = Effect{Applied: true}
		}
	}
	st.Members = sortedKeys(st.members)
	st.Admins = sortedKeys(st.admins)
	st.Permissions = map[string]Permission{}
	for _, x := range st.Members {
		if x == root.Author && len(removals[x]) == 0 {
			st.Permissions[x] = Permission{All: true}
			continue
		}
		var grants []string
		for _, g := range votesFor(kAdd, x) {
			if st.Effects[g].Applied && seesAll(g, x) {
				grants = append(grants, g)
			}
		}
		for _, g := range votesFor(kAdmin, x) {
			if st.Effects[g].Applied && seesAll(g, x) && !prefix[g].members[x] {
				grants = append(grants, g)
			}
		}
		st.Permissions[x] = PermissionOf(grants, grantsIn(rs.e))
	}
	admitted := map[string]bool{root.Author: true}
	for _, id := range order[1:] {
		if e := rs.e[id]; (e.Kind == kAdd || e.Kind == kAdmin) && st.Effects[id].Applied {
			admitted[e.Target] = true
		}
	}
	st.Admitted = sortedKeys(admitted)
	return st
}

func (rs *refResolver) restsOnFork(id, ek string, q int64, thr map[string]int, authed map[string]bool) bool {
	e := rs.e[id]
	dropped := func(x string) bool {
		y := rs.e[x]
		return y.Author == e.Target && y.Seq >= q && y.Kind == kAdmin && authed[x] && thr[x] == 1 && y.Author+"\x00"+rs.resolve(sortedKeys(rs.anc[x])).removedBy[y.Author] == ek
	}
	var keep []string
	for x := range rs.anc[id] {
		out := dropped(x)
		for a := range rs.anc[x] {
			out = out || dropped(a)
		}
		if !out {
			keep = append(keep, x)
		}
	}
	sort.Strings(keep)
	return !rs.resolve(keep).admins[e.Author]
}

func (rs *refResolver) seesEvent(id string, ev *refRemovalEvent, thr map[string]int) bool {
	var seen []string
	for _, v := range ev.votes {
		if rs.anc[id][v] {
			seen = append(seen, v)
		}
	}
	if !ev.admin {
		return len(seen) == 1
	}
	return refEvQuorum(rs, ev, seen, thr, rs.forkSeen(ev.forkKey, func(x string) bool { return rs.anc[id][x] }))
}

func (rs *refResolver) laterThan(ev *refRemovalEvent, id string, thr map[string]int) bool {
	var after []string
	for _, v := range ev.votes {
		if rs.anc[v][id] {
			after = append(after, v)
		}
	}
	if !ev.admin {
		return len(after) == 1
	}
	return refEvQuorum(rs, ev, after, thr, rs.forkSeen(ev.forkKey, func(x string) bool { return rs.anc[x][id] }))
}

func (rs *refResolver) grantReached(v string, votes []string, eligible map[string]bool, removals []*refRemovalEvent, thr map[string]int) bool {
	seen := func(id string) string {
		var out []string
		for _, ev := range removals {
			if rs.seesEvent(id, ev, thr) {
				out = append(out, ev.key)
			}
		}
		return strings.Join(out, ",")
	}
	var group []string
	for _, w := range votes {
		if eligible[w] && rs.seesEarlierRemovals(w, removals, thr) && seen(w) == seen(v) {
			group = append(group, w)
		}
	}
	return refQuorum(rs, group, thr)
}

func (rs *refResolver) seesEarlierRemovals(id string, removals []*refRemovalEvent, thr map[string]int) bool {
	for _, ev := range removals {
		if !rs.seesEvent(id, ev, thr) && !rs.laterThan(ev, id, thr) {
			return false
		}
	}
	return true
}

func (rs *refResolver) genuine(u, id string, root entry, past *State, byKey map[string]*refRemovalEvent, eligible map[string]bool, thr map[string]int, votesFor func(entryKind, string) []string) bool {
	var seen []*refRemovalEvent
	if s := past.removedBy[u]; s != "" {
		for _, k := range strings.Split(s, ",") {
			seen = append(seen, byKey[k])
		}
	}
	if u == root.Author && len(seen) == 0 {
		return true
	}
	var gs []string
	for _, g := range votesFor(kAdmin, u) {
		if !eligible[g] || !rs.anc[id][g] {
			continue
		}
		ok := true
		for _, ev := range seen {
			ok = ok && ev != nil && rs.seesEvent(g, ev, thr)
		}
		if ok {
			gs = append(gs, g)
		}
	}
	return refQuorum(rs, gs, thr)
}

func matchesReference(r ruleSet, es []entry) bool {
	root := rootOf(es)
	a, b := r.resolveRoom(root, es), r.refResolveRoom(root, es)
	return sameState(a, b) && reflect.DeepEqual(a.removedBy, b.removedBy) && reflect.DeepEqual(a.admins, b.admins)
}
