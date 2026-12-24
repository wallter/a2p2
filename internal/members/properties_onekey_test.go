package members

import (
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"
)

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
