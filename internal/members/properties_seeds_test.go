package members

import (
	"fmt"
	"math/rand"
	"reflect"
	"testing"
)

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
