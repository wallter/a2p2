package members

import (
	"fmt"
	"math/rand"
	"reflect"
	"sort"
	"strings"
	"testing"
)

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
