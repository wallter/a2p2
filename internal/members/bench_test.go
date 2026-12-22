package members

import (
	"fmt"
	"testing"
)

func chainOf(n int) []entry {
	es := []entry{newEntry(entry{Author: "A", Seq: 1, Kind: kCreate})}
	for i := 1; i < n; i++ {
		p := es[i-1]
		es = append(es, newEntry(entry{Author: "A", Seq: int64(i + 1), Prev: p.ID, Parents: []string{p.ID}, Kind: kAdd, Target: fmt.Sprintf("M%d", i)}))
	}
	return es
}

func benchResolve(b *testing.B, n int) {
	es := chainOf(n)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		final.resolveRoom(es[0].ID, es)
	}
}

func BenchmarkResolveChain1000(b *testing.B) { benchResolve(b, 1000) }
func BenchmarkResolveChain3000(b *testing.B) { benchResolve(b, 3000) }

func BenchmarkReceiveOneIntoMachineOf3000(b *testing.B) {
	es := chainOf(3000 + b.N)
	m := newMachine(final, es[0])
	m.receive(es[1:3000]...)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if res := m.receive(es[3000+i]); len(res) != 1 || res[0].Disposition != Accepted {
			b.Fatal(res)
		}
	}
}

func forkedChainOf(t testing.TB, n int) []entry {
	r := newRoom(t, "A")
	seen := r.admin("A", "B")
	var mid entry
	for i := 0; i < n; i++ {
		r.add("B", fmt.Sprintf("M%d", i), seen)
		if i == n/2-1 {
			mid = r.last["B"]
		}
	}
	seen = r.last["B"].ID
	for i := 0; i < n; i++ {
		seen = r.remove("A", "B", seen)
	}
	r.fork("B", mid.Seq+1, mid.ID, kAdd, "E", mid.ID)
	return r.entries()
}

func TestRemovalVotesWithoutALoneGrantResolveNoPastAgain(t *testing.T) {
	t.Parallel()
	es := forkedChainOf(t, 200)
	valid := validate(es, map[string]Effect{}, "", final.idOf)
	g := newGraph(final, valid)
	st := g.top()
	if g.nested != 0 {
		t.Fatalf("%d extra resolves, want 0", g.nested)
	}
	if st.admins["B"] {
		t.Fatal("B should be removed")
	}

	r := newRoom(t, "A")
	r.admin("A", "B")
	lastA := r.last["A"]
	addD := r.add("A", "D", r.all()...)
	r.fork("A", lastA.Seq+1, lastA.ID, kAdd, "E", lastA.ID)
	rb := r.remove("B", "A", r.root, lastA.ID, addD)
	g = newGraph(final, validate(r.entries(), map[string]Effect{}, "", final.idOf))
	g.top()
	if g.nested != 0 {
		t.Fatalf("%d extra resolves for a grant before the fork, want 0", g.nested)
	}
	wantApplied(t, final.resolve(r.entries()), rb)

	r, honest, f := soleAdminFork(t, 3)
	r.next("X", kRemove, "A", f)
	r.remove("B", "A", honest...)
	r.remove("C", "A", honest...)
	g = newGraph(final, validate(r.entries(), map[string]Effect{}, "", final.idOf))
	g.top()
	if g.nested == 0 || g.nested > 3*len(g.e) {
		t.Fatalf("%d extra resolves for three votes in %d entries", g.nested, len(g.e))
	}
}

func BenchmarkResolveForkedChainWith300Votes(b *testing.B) {
	es := forkedChainOf(b, 300)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		final.resolve(es)
	}
}
