package members

import (
	"math/rand"
	"reflect"
	"testing"
)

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
