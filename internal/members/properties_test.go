package members

import (
	"fmt"
	"math/rand"
	"os"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
)

var machinesUnderTest = []string{"A", "B", "C", "D"}

func deep() bool { return os.Getenv("A2P2_MODEL_DEEP") == "1" }

type history struct {
	es   []entry
	key  string
	last map[string]entry
}

func (h history) ids() []string {
	out := make([]string, len(h.es))
	for i, e := range h.es {
		out[i] = e.ID
	}
	return out
}

func (h history) with(e entry) history {
	n := history{es: append(append([]entry(nil), h.es...), e), last: map[string]entry{}}
	for k, v := range h.last {
		n.last[k] = v
	}
	n.last[e.Author] = e
	ids := n.ids()
	sort.Strings(ids)
	n.key = strings.Join(ids, ",")
	return n
}

func downsets(es []entry, must string) [][]entry {
	idx := map[string]int{}
	for i, e := range es {
		idx[e.ID] = i
	}
	need := make([]uint32, len(es))
	for i, e := range es {
		for _, p := range e.Parents {
			need[i] |= 1 << idx[p]
		}
	}
	var out [][]entry
	for mask := uint32(1); mask < 1<<len(es); mask++ {
		if mask&1 == 0 || (must != "" && mask&(1<<idx[must]) == 0) {
			continue
		}
		ok := true
		for i := range es {
			if mask&(1<<i) != 0 && need[i]&^mask != 0 {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		var d []entry
		for i := range es {
			if mask&(1<<i) != 0 {
				d = append(d, es[i])
			}
		}
		out = append(out, d)
	}
	return out
}

type cache map[string]*State

func (c cache) resolve(rules ruleSet, es []entry) State {
	return rules.resolveShared(es, c, rootOf(es))
}

func rootOf(es []entry) string {
	for _, e := range es {
		if e.Kind == kCreate {
			return e.ID
		}
	}
	return ""
}

func idsOf(es []entry) []string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.ID
	}
	return out
}

func machinesOf(h history) []string {
	m := map[string]bool{}
	for _, x := range machinesUnderTest {
		m[x] = true
	}
	for _, e := range h.es {
		m[e.Author] = true
		if e.Target != "" {
			m[e.Target] = true
		}
	}
	return sortedKeys(m)
}

func honestNext(rules ruleSet, h history, c cache) []entry {
	var out []entry
	ms := machinesOf(h)
	for _, u := range ms {
		prev := h.last[u]
		for _, d := range downsets(h.es, prev.ID) {
			p := c.resolve(rules, d)
			if !p.admins[u] {
				continue
			}
			for _, x := range ms {
				if x == u {
					continue
				}
				base := entry{Author: u, Seq: prev.Seq + 1, Prev: prev.ID, Parents: idsOf(d), Target: x}
				if !p.members[x] {
					e := base
					e.Kind = kAdd
					out = append(out, newEntry(e))
				}
				if !p.admins[x] {
					e := base
					e.Kind = kAdmin
					out = append(out, newEntry(e))
				}
				if p.members[x] {
					e := base
					e.Kind = kRemove
					out = append(out, newEntry(e))
				}
			}
		}
	}
	return out
}

func extend(rules ruleSet, start history, n int, c cache) [][]history {
	levels := [][]history{{start}}
	for i := 0; i < n; i++ {
		seen := map[string]bool{}
		var next []history
		for _, h := range levels[i] {
			for _, e := range honestNext(rules, h, c) {
				nh := h.with(e)
				if !seen[nh.key] {
					seen[nh.key] = true
					next = append(next, nh)
				}
			}
		}
		levels = append(levels, next)
	}
	return levels
}

func honestHistories(rules ruleSet, n int, c cache) [][]history {
	root := newEntry(entry{Author: "A", Seq: 1, Kind: kCreate})
	return extend(rules, history{}.with(root), n, c)
}

func bound() int {
	if deep() {
		return 5
	}
	return 4
}

var (
	histCacheMu sync.Mutex
	histCache   = map[int][][]history{}
)

func histories(t *testing.T) [][]history {
	n := bound()
	histCacheMu.Lock()
	defer histCacheMu.Unlock()
	if h, ok := histCache[n]; ok {
		return h
	}
	h := honestHistories(final, n, cache{})
	total := 0
	for _, l := range h {
		total += len(l)
	}
	t.Logf("%d honest histories up to %d entries after create", total, n)
	histCache[n] = h
	return h
}

func describe(es []entry) string {
	var b strings.Builder
	name := map[string]string{}
	for i, e := range es {
		name[e.ID] = fmt.Sprintf("e%d", i)
	}
	for _, e := range es {
		var ps []string
		for _, p := range e.Parents {
			ps = append(ps, name[p])
		}
		fmt.Fprintf(&b, "  %s: %s#%d %s %s seen=%v\n", name[e.ID], e.Author, e.Seq, e.Kind, e.Target, ps)
	}
	return b.String()
}

func ancestorsOf(es []entry) map[string]map[string]bool {
	by := map[string]entry{}
	for _, e := range es {
		by[e.ID] = e
	}
	anc := map[string]map[string]bool{}
	var walk func(string) map[string]bool
	walk = func(id string) map[string]bool {
		if a, ok := anc[id]; ok {
			return a
		}
		a := map[string]bool{}
		for _, p := range by[id].Parents {
			a[p] = true
			for q := range walk(p) {
				a[q] = true
			}
		}
		anc[id] = a
		return a
	}
	for _, e := range es {
		walk(e.ID)
	}
	return anc
}

func sawFork(es []entry, past map[string]bool, author string) bool {
	at := map[int64]string{}
	for _, e := range es {
		if e.Author != author || !past[e.ID] {
			continue
		}
		if o, ok := at[e.Seq]; ok && o != e.ID {
			return true
		}
		at[e.Seq] = e.ID
	}
	return false
}

func checkPermissions(es []entry, st State) error {

	if len(st.Permissions) != len(st.Members) {
		return fmt.Errorf("permissions for %d machines, %d members", len(st.Permissions), len(st.Members))
	}
	by2 := map[string]entry{}
	for _, e := range es {
		by2[e.ID] = e
	}
	for _, m := range st.Members {
		p, ok := st.Permissions[m]
		if !ok {
			return fmt.Errorf("member %s has no permission", m)
		}
		all := len(p.Grants) > 0
		heads := map[string]map[string]bool{}
		for _, g := range p.Grants {
			e := by2[g]
			if !st.Effects[g].Applied || e.Target != m || (e.Kind != kAdd && e.Kind != kAdmin) {
				return fmt.Errorf("permission of %s uses %s, not a grant of it that took effect", m, g)
			}
			if !e.History {
				all = false
				for a, ids := range e.From {
					if heads[a] == nil {
						heads[a] = map[string]bool{}
					}
					for _, id := range ids {
						heads[a][id] = true
					}
				}
			}
		}
		if len(p.Grants) > 0 && (p.All != all || p.Closed) {
			return fmt.Errorf("permission of %s: all=%v closed=%v, grants give all=%v", m, p.All, p.Closed, all)
		}
		for a, ids := range p.From {
			if len(ids) != len(heads[a]) {
				return fmt.Errorf("permission of %s: frontier for %s is not the union of its grants'", m, a)
			}
		}
		if len(p.From) != len(heads) {
			return fmt.Errorf("permission of %s: frontier authors differ from its grants'", m)
		}
	}
	return nil
}

func checkInvariants(es []entry, st State) error {
	anc := ancestorsOf(es)
	for _, e := range es {
		ef, ok := st.Effects[e.ID]
		if !ok || (!ef.Applied && ef.Reason == "") {
			return fmt.Errorf("P6: entry %s has neither effect nor reason", e.ID)
		}
	}

	by := map[string]entry{}
	for _, e := range es {
		by[e.ID] = e
	}
	basis := func(id string) string {
		var past []entry
		for p := range anc[id] {
			past = append(past, by[p])
		}
		return resolveSet(past).removedBy[by[id].Target]
	}
	for _, r := range es {
		if r.Kind != kRemove || !st.Effects[r.ID].Applied || !st.members[r.Target] {
			continue
		}
		var group []entry
		authors := map[string]bool{}
		for _, v := range es {
			if v.Kind == kRemove && v.Target == r.Target && st.Effects[v.ID].Applied && basis(v.ID) == basis(r.ID) {
				group = append(group, v)
				authors[v.Author] = true
			}
		}
		readmitted := false
		for _, a := range es {
			if (a.Kind != kAdd && a.Kind != kAdmin) || a.Target != r.Target || !st.Effects[a.ID].Applied {
				continue
			}
			seen := map[string]bool{}
			for _, v := range group {
				if anc[a.ID][v.ID] {
					seen[v.Author] = true
				}
			}

			if len(seen) > 0 && sawFork(es, anc[a.ID], r.Target) {
				seen[r.Target] = true
			}
			if anc[a.ID][r.ID] || len(seen) >= len(authors) || len(seen) >= 2 {
				readmitted = true
			}
		}
		if !readmitted {
			return fmt.Errorf("P2: %s removed by %s is a member again without an add that saw the removal", r.Target, r.ID)
		}
	}
	for _, x := range st.Admins {
		ok := false
		for _, e := range es {
			if (e.Kind == kCreate && e.Author == x) || (e.Kind == kAdmin && e.Target == x && st.Effects[e.ID].Applied) {
				ok = true
			}
		}
		if !ok {
			return fmt.Errorf("P5: %s is an admin with no grant", x)
		}
	}
	for _, m := range st.Admins {
		if !st.members[m] {
			return fmt.Errorf("an admin %s is not a member", m)
		}
	}

	want := map[string]bool{}
	for _, e := range es {
		if e.Kind == kCreate && st.Effects[e.ID].Applied {
			want[e.Author] = true
		}
		if (e.Kind == kAdd || e.Kind == kAdmin) && st.Effects[e.ID].Applied {
			want[e.Target] = true
		}
	}
	if strings.Join(sortedKeys(want), ",") != strings.Join(st.Admitted, ",") {
		return fmt.Errorf("Admitted is %v, admissions that took effect give %v", st.Admitted, sortedKeys(want))
	}
	in := map[string]bool{}
	for _, x := range st.Admitted {
		in[x] = true
	}
	for _, m := range st.Members {
		if !in[m] {
			return fmt.Errorf("member %s is not in Admitted", m)
		}
	}
	return checkPermissions(es, st)
}

func TestEveryHonestHistoryResolvesSameInAnyOrderAndKeepsInvariants(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(1))
	c := cache{}
	for _, level := range histories(t) {
		for _, h := range level {
			st := resolveSet(h.es)
			if err := checkInvariants(h.es, st); err != nil {
				t.Fatalf("%v\n%s", err, describe(h.es))
			}
			if !checkRenaming(h.es, "1") {
				t.Fatalf("the result depends on the id function\n%s", describe(h.es))
			}
			if !matchesReference(final, h.es) {
				t.Fatalf("the resolver differs from the reference\n%s", describe(h.es))
			}
			if err := checkLocalEffect(final, h, c); err != nil {
				t.Fatal(err)
			}
			shuffled := append([]entry(nil), h.es...)
			rng.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
			shuffled = append(shuffled, shuffled[0])
			if got := resolveSet(shuffled); !reflect.DeepEqual(got.Members, st.Members) || !reflect.DeepEqual(got.Admins, st.Admins) || !reflect.DeepEqual(got.Admitted, st.Admitted) || !reflect.DeepEqual(got.Permissions, st.Permissions) || !reflect.DeepEqual(got.Effects, st.Effects) {
				t.Fatalf("P1: order changed the result (seed 1)\n%s", describe(h.es))
			}
		}
	}
}

func TestMachinesReceivingSameEntriesInAnyOrderAgree(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(2))
	levels := histories(t)
	orders := 2
	if deep() {
		orders = 5
	}
	for _, h := range levels[len(levels)-1] {
		want := resolveSet(h.es)
		for k := 0; k < orders; k++ {
			es := append([]entry(nil), h.es...)
			rng.Shuffle(len(es), func(i, j int) { es[i], es[j] = es[j], es[i] })
			m := newMachine(final, h.es[0])
			for _, e := range es {
				m.receive(e)
			}
			if got := m.State(); len(m.entries()) != len(h.es) || !reflect.DeepEqual(got.Members, want.Members) || !reflect.DeepEqual(got.Admins, want.Admins) || !reflect.DeepEqual(got.Admitted, want.Admitted) || !reflect.DeepEqual(got.Permissions, want.Permissions) {
				t.Fatalf("P1: machine disagrees (seed 2)\n%s", describe(h.es))
			}
		}
	}
}

func attackNext(h history, k string) []entry {
	prev := h.last[k]
	var out []entry
	if c := newEntry(entry{Author: k, Seq: 1, Kind: kCreate}); c.ID != rootOf(h.es) {
		out = append(out, c)
	}
	targets := append(machinesOf(h), "X")
	for _, d := range downsets(h.es, prev.ID) {
		for _, x := range targets {
			base := entry{Author: k, Seq: prev.Seq + 1, Prev: prev.ID, Parents: idsOf(d), Target: x}
			for _, kind := range []entryKind{kAdd, kAdmin, kRemove} {
				e := base
				e.Kind = kind
				out = append(out, newEntry(e))
			}
		}
	}
	return out
}

func forkNext(h history, k string) []entry {
	var out []entry
	targets := append(machinesOf(h), "X")
	for _, x := range h.es {
		if x.Author != k || x.Kind == kCreate {
			continue
		}
		for _, d := range downsets(h.es, x.Prev) {
			ok := true
			for _, y := range d {
				if y.Author == k && y.Seq >= x.Seq {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
			for _, t := range targets {
				base := entry{Author: k, Seq: x.Seq, Prev: x.Prev, Parents: idsOf(d), Target: t}
				for _, kind := range []entryKind{kAdd, kAdmin, kRemove} {
					e := base
					e.Kind = kind
					if e = newEntry(e); e.ID != x.ID {
						out = append(out, e)
					}
				}
			}
		}
	}
	return out
}

func withForks(h history, k string) []entry { return append(attackNext(h, k), forkNext(h, k)...) }

func signingKeys(h, cur history, k string) []string {
	own := map[string]bool{}
	for _, x := range machinesOf(h) {
		own[x] = true
	}
	keys := map[string]bool{k: true}
	for changed := true; changed; {
		changed = false
		for _, e := range cur.es[len(h.es):] {
			if e.Kind == kAdmin && keys[e.Author] && !own[e.Target] && !keys[e.Target] {
				keys[e.Target] = true
				changed = true
			}
		}
	}
	return sortedKeys(keys)
}

func withMinted(h, cur history, k string) []entry {
	var out []entry
	for _, x := range signingKeys(h, cur, k) {
		out = append(out, withForks(cur, x)...)
	}
	return out
}

func p3Violation(s0, s1 State, k string) string {
	for _, y := range s0.Admins {
		if y != k && !s1.admins[y] {
			return "removed admin " + y
		}
	}
	for _, z := range s1.Admins {
		if !s0.admins[z] {
			return "new admin " + z
		}
	}
	return ""
}

func atRest(h history, s State) bool {
	for _, e := range h.es {
		r := s.Effects[e.ID].Reason
		if r == ReasonNeedsSecond || (e.Kind == kAdmin && (r == ReasonRemovalWins || r == ReasonAfterCut)) || (e.Kind == kRemove && r == ReasonFork) {
			return false
		}
	}
	return true
}

type p3Result struct {
	checked int
	forks   int
	example string
}

func searchP3(rules ruleSet, levels [][]history, depth int, shared cache) p3Result {
	return searchP3With(rules, levels, depth, shared, 3, attackNext, nil)
}

func searchP3With(rules ruleSet, levels [][]history, depth int, shared cache, minAdmins int, gen func(history, string) []entry, rng *rand.Rand) p3Result {
	var res p3Result
	for _, level := range levels {
		for _, h := range level {
			c := shared
			if c == nil {
				c = cache{}
			}
			s0 := c.resolve(rules, h.es)
			if len(s0.Admins) < minAdmins || !atRest(h, s0) {
				continue
			}
			keys := map[string]bool{}
			for _, e := range h.es {
				keys[e.Author] = true
			}
			for _, a := range s0.Admins {
				keys[a] = true
			}
			for _, k := range sortedKeys(keys) {
				frontier := []history{h}
				for d := 0; d < depth; d++ {
					var next []history
					for _, cur := range frontier {
						for _, e := range gen(cur, k) {
							nh := cur.with(e)
							res.checked++
							s1 := c.resolve(rules, nh.es)
							if res.checked%16 == 0 && !matchesReference(rules, nh.es) {
								res.example = "the resolver differs from the reference\n" + describe(nh.es)
								return res
							}
							if rng != nil {
								es := append([]entry(nil), nh.es...)
								rng.Shuffle(len(es), func(i, j int) { es[i], es[j] = es[j], es[i] })
								if got := rules.resolveRoom(rootOf(nh.es), es); !reflect.DeepEqual(got.Admins, s1.Admins) || !reflect.DeepEqual(got.Admitted, s1.Admitted) || !reflect.DeepEqual(got.Permissions, s1.Permissions) || !reflect.DeepEqual(got.Members, s1.Members) || !reflect.DeepEqual(got.Effects, s1.Effects) {
									res.example = "P1: order changed the result\n" + describe(nh.es)
									return res
								}
							}
							if v := p3Violation(s0, s1, k); v != "" {
								if res.example == "" || len(nh.es) < strings.Count(res.example, "\n") {
									res.example = fmt.Sprintf("key %s: %s\n%s", k, v, describe(nh.es))
								}
							}
							if d+1 < depth {
								next = append(next, nh)
							}
						}
					}
					frontier = next
				}
			}
		}
	}
	return res
}

func TestOneKeyCannotChangeAdminSetOnceThereAreThreeAdmins(t *testing.T) {
	t.Parallel()
	depth := 1
	if deep() {
		depth = 2
	}
	res := searchP3(final, histories(t), depth, nil)
	t.Logf("P3: %d attack sets checked at depth %d", res.checked, depth)
	if res.example != "" {
		t.Fatalf("P3 violated:\n%s", res.example)
	}
}

func TestLossOfAnyOneAdminIsSurvivable(t *testing.T) {
	t.Parallel()
	c := cache{}
	for _, level := range histories(t) {
		for _, h := range level {
			if err := checkLossSurvivable(h, c); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func checkLossSurvivable(h history, c cache) error {
	st := c.resolve(final, h.es)
	if len(st.Admins) != 3 {
		return nil
	}
	for _, lost := range st.Admins {
		var live []string
		for _, a := range st.Admins {
			if a != lost {
				live = append(live, a)
			}
		}
		cur := h
		sign := func(u string, kind entryKind, target string) {
			prev := cur.last[u]
			cur = cur.with(newEntry(entry{Author: u, Seq: prev.Seq + 1, Prev: prev.ID, Parents: cur.ids(), Kind: kind, Target: target}))
		}
		sign(live[0], kAdd, "N")
		sign(live[0], kRemove, "N")
		if s := c.resolve(final, cur.es); s.members["N"] {
			return fmt.Errorf("P4: one admin could not remove a member\n%s", describe(cur.es))
		}
		sign(live[0], kRemove, lost)
		sign(live[1], kRemove, lost)
		sign(live[0], kAdmin, "R")
		sign(live[1], kAdmin, "R")
		s := c.resolve(final, cur.es)
		if len(s.Admins) != 3 || s.members[lost] || !s.admins["R"] {
			return fmt.Errorf("P4: could not replace %s: admins %v\n%s", lost, s.Admins, describe(cur.es))
		}
	}
	return nil
}

func TestResolveGivesEveryEntryAReasonOnArbitraryInput(t *testing.T) {
	t.Parallel()
	const seed = 3
	rng := rand.New(rand.NewSource(seed))
	keys := []string{"A", "B", "C", "Z", ""}
	kinds := []entryKind{kCreate, kAdd, kRemove, kAdmin, "bogus"}
	n := 3000
	if deep() {
		n = 100000
	}
	for i := 0; i < n; i++ {
		var es []entry
		es = append(es, newEntry(entry{Author: "A", Seq: 1, Kind: kCreate}))
		for j := 0; j < 1+rng.Intn(8); j++ {
			e := entry{Author: keys[rng.Intn(len(keys))], Seq: int64(rng.Intn(4)), Kind: kinds[rng.Intn(len(kinds))], Target: keys[rng.Intn(len(keys))]}
			switch rng.Intn(3) {
			case 0:
				e.History = true
			case 1:
				e.From = map[string][]string{keys[rng.Intn(3)]: {es[rng.Intn(len(es))].ID}}
			}
			for k := 0; k < 1+rng.Intn(3); k++ {
				p := es[rng.Intn(len(es))].ID
				if rng.Intn(10) == 0 {
					p = "missing"
				}
				e.Parents = append(e.Parents, p)
			}
			if rng.Intn(2) == 0 {
				e.Prev = e.Parents[0]
			}
			e = newEntry(e)
			if rng.Intn(20) == 0 {
				e.ID = "tampered"
			}
			es = append(es, e)
		}

		var extras []string
		if rng.Intn(3) == 0 {
			c := newEntry(entry{Author: keys[rng.Intn(len(keys)-1)], Seq: 1, Kind: kCreate})
			if c.ID != es[0].ID {
				extras = append(extras, c.ID)
				es = append(es, c, newEntry(entry{Author: c.Author, Seq: 2, Prev: c.ID, Kind: kAdd, Target: "Z", Parents: []string{c.ID, es[0].ID}}))
			}
		}
		rootID := es[0].ID
		st := resolveSet(es)
		pinned := final.resolveRoom(rootID, es)
		for _, s := range []State{st, pinned} {
			for _, e := range es {
				if ef, ok := s.Effects[e.ID]; !ok || (!ef.Applied && ef.Reason == "") {
					t.Fatalf("seed %d case %d: entry without effect or reason\n%s", seed, i, describe(es))
				}
			}
		}

		if len(extras) > 0 {
			if pinned.Effects[extras[0]].Reason != ReasonOtherCreate {
				t.Fatalf("seed %d case %d: second create not refused\n%s", seed, i, describe(es))
			}
			var rest []entry
			for _, e := range es {
				if e.ID != extras[0] && !(e.Kind == kAdd && e.Target == "Z" && e.Prev == extras[0]) {
					rest = append(rest, e)
				}
			}
			without := final.resolveRoom(es[0].ID, rest)
			cut, w2 := pinned, without
			cut.Effects, w2.Effects = nil, nil
			if !sameState(cut, w2) {
				t.Fatalf("seed %d case %d: second create changed the room\n%s", seed, i, describe(es))
			}
		}
		if err := checkPermissions(es, pinned); err != nil {
			t.Fatalf("seed %d case %d: %v\n%s", seed, i, err, describe(es))
		}
		rng.Shuffle(len(es), func(i, j int) { es[i], es[j] = es[j], es[i] })
		if got := resolveSet(es); !reflect.DeepEqual(got.Members, st.Members) || !reflect.DeepEqual(got.Admins, st.Admins) || !reflect.DeepEqual(got.Admitted, st.Admitted) || !reflect.DeepEqual(got.Permissions, st.Permissions) || !reflect.DeepEqual(got.Effects, st.Effects) {
			t.Fatalf("seed %d case %d: P1: order changed the result\n%s", seed, i, describe(es))
		}
		if got := final.resolveRoom(rootID, es); !reflect.DeepEqual(got, pinned) {
			t.Fatalf("seed %d case %d: P1 (pinned): order changed the result\n%s", seed, i, describe(es))
		}
	}
}

func historyOf(r *room) history {
	es := r.entries()
	anc := ancestorsOf(es)
	sort.Slice(es, func(i, j int) bool {
		if a, b := len(anc[es[i].ID]), len(anc[es[j].ID]); a != b {
			return a < b
		}
		return es[i].ID < es[j].ID
	})
	h := history{}
	for _, e := range es {
		h = h.with(e)
	}
	return h
}

func TestOneKeyCannotChangeAdminSetInLargerRooms(t *testing.T) {
	t.Parallel()
	var starts []history
	r, _ := threeAdmins(t)
	r.add("A", "D", r.all()...)
	r.admin("A", "D", r.all()...)
	r.admin("C", "D", r.all()...)
	starts = append(starts, historyOf(r))
	r2, h0 := threeAdmins(t)
	r2.remove("A", "C", h0...)
	r2.remove("B", "C", r2.all()...)
	r2.admin("A", "D", r2.all()...)
	r2.admin("B", "D", r2.all()...)
	starts = append(starts, historyOf(r2))
	depth := 1
	if deep() {
		depth = 2
	}
	res := searchP3(final, [][]history{starts}, depth, nil)
	t.Logf("P3 (larger rooms): %d attack sets checked at depth %d", res.checked, depth)
	if res.example != "" {
		t.Fatalf("P3 violated:\n%s", res.example)
	}
}

func hasFork(es []entry, k string) bool {
	all := map[string]bool{}
	for _, e := range es {
		all[e.ID] = true
	}
	return sawFork(es, all, k)
}

func searchForks(levels [][]history, depth, minAdmins int, rng *rand.Rand) p3Result {
	var res p3Result
	fail := func(msg string, es []entry) p3Result {
		res.example = msg + "\n" + describe(es)
		return res
	}
	for _, level := range levels {
		for _, h := range level {
			c := cache{}
			s0 := c.resolve(final, h.es)
			if len(s0.Admins) < minAdmins || !atRest(h, s0) {
				continue
			}
			keys := map[string]bool{}
			for _, e := range h.es {
				keys[e.Author] = true
			}
			for _, k := range sortedKeys(keys) {
				frontier := []history{h}
				for d := 0; d < depth; d++ {
					var next []history
					for _, cur := range frontier {
						for _, e := range withMinted(h, cur, k) {
							nh := cur.with(e)
							res.checked++
							s1 := c.resolve(final, nh.es)
							es := append([]entry(nil), nh.es...)
							rng.Shuffle(len(es), func(i, j int) { es[i], es[j] = es[j], es[i] })
							if got := final.resolveRoom(rootOf(nh.es), es); !reflect.DeepEqual(got.Effects, s1.Effects) || !reflect.DeepEqual(got.Admins, s1.Admins) || !reflect.DeepEqual(got.Admitted, s1.Admitted) || !reflect.DeepEqual(got.Permissions, s1.Permissions) || !reflect.DeepEqual(got.Members, s1.Members) {
								return fail("P1: order changed the result", nh.es)
							}
							if res.checked%16 == 0 && !checkRenaming(nh.es, "1") {
								return fail("the result depends on the id function", nh.es)
							}
							if res.checked%4 == 0 && !matchesReference(final, nh.es) {
								return fail("the resolver differs from the reference", nh.es)
							}
							attack := nh.es[len(h.es):]
							if !hasFork(nh.es, k) {
								if v := p3Violation(s0, s1, k); v != "" {
									return fail("key "+k+": "+v, nh.es)
								}
							} else {
								res.forks++
								m1, m2 := machineWith(h.es), machineWith(h.es)
								m1.receive(attack...)
								for i := len(attack) - 1; i >= 0; i-- {
									m2.receive(attack[i])
								}
								for _, m := range []*Machine{m1, m2} {
									if v := p3Violation(s0, m.State(), k); v != "" {
										return fail("key "+k+" (machine): "+v, nh.es)
									}
								}
								for _, y := range s0.Admins {
									if y == k {
										continue
									}
									rm := settleBy(m1, nh, y, k)
									s2 := final.resolveRoom(rootOf(nh.es), append(append([]entry(nil), nh.es...), rm))

									unsettled := s2.admins[k]
									for _, z := range s0.Admins {
										if unsettled {
											break
										}
										if z != k && !s2.admins[z] {
											return fail("key "+k+": settled by "+y+", removed admin "+z, append(nh.es, rm))
										}
									}
									for _, z := range s2.Admins {
										if !unsettled && !s0.admins[z] {
											return fail("key "+k+": settled by "+y+", new admin "+z, append(nh.es, rm))
										}
									}
									a, b := machineWith(h.es), machineWith(h.es)
									a.receive(attack...)
									a.receive(rm)
									for i := len(attack) - 1; i >= 0; i-- {
										b.receive(attack[i])
									}
									b.receive(rm)
									a.receive(b.offer()...)
									b.receive(a.offer()...)
									if !sameState(a.State(), b.State()) {
										return fail("key "+k+": settled by "+y+", machines disagree", append(nh.es, rm))
									}
									if v := p3Violation(s0, a.State(), k); v != "" {
										return fail("key "+k+": settled by "+y+" (machine): "+v, append(nh.es, rm))
									}
								}
							}
							if d+1 < depth {
								next = append(next, nh)
							}
						}
					}
					frontier = next
				}
			}
		}
	}
	return res
}

func settleBy(m *Machine, h history, y, k string) entry {
	e := entry{Author: y, Kind: kRemove, Target: k, Seq: 1, Parents: idsOf(m.entries())}
	if p, ok := h.last[y]; ok {
		e.Seq, e.Prev = p.Seq+1, p.ID
	}
	return newEntry(e)
}

func TestOneKeyCannotChangeAdminSetByForkingItsOwnChain(t *testing.T) {
	t.Parallel()
	depth := 1
	if deep() {
		depth = 2
	}
	rng := rand.New(rand.NewSource(12))

	levels := histories(t)
	res := searchForks(levels[:3], 1, 2, rng)
	if deep() {
		res = searchForks(levels, 1, 2, rng)
		if res.example == "" {
			r2 := searchForks(levels[:3], depth, 2, rng)
			r2.checked += res.checked
			r2.forks += res.forks
			res = r2
		}
	}
	t.Logf("forks (two and three admins): %d attack sets, %d with a fork", res.checked, res.forks)
	if res.example != "" {
		t.Fatalf("violated:\n%s", res.example)
	}

	minted := [][]history{levels[1]}
	if deep() {
		minted = append(minted, []history{seeds(t)["three admins"]})
	}
	res = searchForks(minted, 2, 2, rng)
	t.Logf("forks two deep, with keys the fork made admins: %d attack sets, %d with a fork", res.checked, res.forks)
	if res.example != "" {
		t.Fatalf("violated:\n%s", res.example)
	}
	var starts []history
	names := []string{"four admins, one stale"}
	if deep() {
		names = append(names, "admin replaced", "removal complete, more voters", "fork settled")
	}
	for _, name := range names {
		starts = append(starts, seeds(t)[name])
	}
	res = searchForks([][]history{starts}, 1, 2, rng)
	t.Logf("forks (larger rooms): %d attack sets, %d with a fork", res.checked, res.forks)
	if res.example != "" {
		t.Fatalf("violated:\n%s", res.example)
	}
}

func seeds(t *testing.T) map[string]history {
	out := map[string]history{}
	r, _ := threeAdmins(t)
	out["three admins"] = historyOf(r)

	r = newRoom(t, "A")
	r.admin("A", "B")
	r.add("A", "D")
	r.admin("A", "C", r.all()...)
	r.admin("B", "C", r.all()...)
	h0 := r.all()
	r.remove("B", "A", h0...)
	r.remove("C", "A", h0...)
	r.add("B", "A", r.all()...)
	r.admin("B", "A", r.all()...)
	r.admin("C", "A", r.all()...)
	out["admin removed and re-promoted"] = historyOf(r)

	r, _ = threeAdmins(t)
	r.admin("A", "D", r.all()...)
	r.admin("B", "D", r.all()...)
	h0 = r.all()
	lastB := r.last["B"]
	addD := r.add("B", "D", h0...)
	addE := r.fork("B", lastB.Seq+1, lastB.ID, kAdd, "E", h0...)
	r.remove("A", "B", append(h0, addD)...)
	r.remove("C", "B", append(h0, addE)...)
	out["fork settled"] = historyOf(r)

	r, _ = threeAdmins(t)
	r.add("A", "D", r.all()...)
	r.admin("A", "D", r.all()...)
	r.admin("C", "D", r.all()...)
	out["four admins, one stale"] = historyOf(r)

	r, h0 = threeAdmins(t)
	r.remove("A", "C", h0...)
	r.remove("B", "C", r.all()...)
	r.admin("A", "D", r.all()...)
	r.admin("B", "D", r.all()...)
	out["admin replaced"] = historyOf(r)

	r, _ = threeAdmins(t)
	r.admin("A", "D", r.all()...)
	r.admin("B", "D", r.all()...)
	r.admin("A", "E", r.all()...)
	r.admin("B", "E", r.all()...)
	h0 = r.all()
	r.add("C", "X", h0...)
	r.remove("A", "C", h0...)
	r.remove("B", "C", h0...)
	out["removal complete, more voters"] = historyOf(r)

	r, _ = threeAdmins(t)
	r.admin("A", "D", r.all()...)
	r.admin("B", "D", r.all()...)
	r.remove("A", "A", r.all()...)
	r.remove("B", "A", r.all()...)
	out["self-vote"] = historyOf(r)
	return out
}

func checkLocalEffect(rules ruleSet, h history, c cache) error {
	s0 := c.resolve(rules, h.es)
	if !atRest(h, s0) {
		return nil
	}
	sign := func(cur history, u string, kind entryKind, x string) history {
		prev := cur.last[u]
		return cur.with(newEntry(entry{Author: u, Seq: prev.Seq + 1, Prev: prev.ID, Parents: cur.ids(), Kind: kind, Target: x}))
	}
	for _, x := range append(machinesOf(h), "N") {
		var others []string
		for _, a := range s0.Admins {
			if a != x {
				others = append(others, a)
			}
		}
		if len(others) == 0 {
			continue
		}
		need := 1
		if len(s0.Admins) > 1 {
			need = 2
		}
		var trials []history
		switch {
		case !s0.members[x]:
			trials = append(trials, sign(h, others[0], kAdd, x))
		case !s0.admins[x]:
			trials = append(trials, sign(h, others[0], kRemove, x))
		}
		if len(others) >= need && !s0.admins[x] {
			t := sign(h, others[0], kAdmin, x)
			if need == 2 {
				t = sign(t, others[1], kAdmin, x)
			}
			trials = append(trials, t)
		}
		if s0.admins[x] && len(others) >= 2 {
			t := sign(h, others[0], kRemove, x)
			trials = append(trials, sign(t, others[1], kRemove, x))
		}
		for _, t := range trials {
			s1 := c.resolve(rules, t.es)
			for _, y := range append(machinesOf(t), "N") {
				if y != x && (s0.members[y] != s1.members[y] || s0.admins[y] != s1.admins[y]) {
					return fmt.Errorf("P7: a change to %s also changed %s\n%s", x, y, describe(t.es))
				}
			}
		}
	}
	return nil
}

func TestSeededRoomsKeepEveryProperty(t *testing.T) {
	t.Parallel()
	steps, depth := 1, 1
	if deep() {
		steps, depth = 2, 2
	}
	rng := rand.New(rand.NewSource(4))
	for name, start := range seeds(t) {
		c := cache{}
		levels := extend(final, start, steps, c)
		n := 0
		for _, level := range levels {
			for _, h := range level {
				n++
				st := c.resolve(final, h.es)
				if err := checkInvariants(h.es, st); err != nil {
					t.Fatalf("%s: %v\n%s", name, err, describe(h.es))
				}
				if err := checkLocalEffect(final, h, c); err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				if err := checkLossSurvivable(h, c); err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				if !checkRenaming(h.es, "1") {
					t.Fatalf("%s: the result depends on the id function\n%s", name, describe(h.es))
				}
				if !matchesReference(final, h.es) {
					t.Fatalf("%s: the resolver differs from the reference\n%s", name, describe(h.es))
				}
				es := append([]entry(nil), h.es...)
				rng.Shuffle(len(es), func(i, j int) { es[i], es[j] = es[j], es[i] })
				if got := resolveSet(es); !reflect.DeepEqual(got.Members, st.Members) || !reflect.DeepEqual(got.Admins, st.Admins) || !reflect.DeepEqual(got.Admitted, st.Admitted) || !reflect.DeepEqual(got.Permissions, st.Permissions) {
					t.Fatalf("%s: P1: order changed the result (seed 4)\n%s", name, describe(h.es))
				}
			}
		}

		attackFrom := levels[:1]
		if deep() {
			attackFrom = levels
		}
		res := searchP3(final, attackFrom, 1, c)
		checked := res.checked
		if res.example == "" && depth > 1 {
			res = searchP3(final, levels[:1], depth, nil)
			checked += res.checked
		}
		t.Logf("%s: %d histories, %d attack sets", name, n, checked)
		if res.example != "" {
			t.Fatalf("%s: P3 violated:\n%s", name, res.example)
		}
	}
}
