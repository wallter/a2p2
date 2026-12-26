package members

import (
	"slices"
	"testing"
)

func TestForkSettledWhenRemovedAsAdminThoughRePromotedInOneBatch(t *testing.T) {
	t.Parallel()
	r, h0 := threeAdmins(t)
	lastB := r.last["B"]
	b1 := r.add("B", "D", h0...)
	b2 := r.fork("B", lastB.Seq+1, lastB.ID, kAdd, "E", h0...)

	m1 := machineWith(r.entries(h0...))
	m1.receive(r.byID[b1], r.byID[b2])
	m2 := machineWith(r.entries(h0...))
	m2.receive(r.byID[b2], r.byID[b1])
	if !holds(m1, b1) || holds(m1, b2) || !holds(m2, b2) || holds(m2, b1) {
		t.Fatalf("the first branch seen should be kept: %v / %v", m1.State().Members, m2.State().Members)
	}

	rm := r.remove("A", "B", append(h0, b1)...)
	addB := r.add("A", "B", append(h0, rm, b1, b2)...)
	p1 := r.admin("A", "B", append(h0, rm, addB)...)
	p2 := r.admin("C", "B", append(h0, rm, addB)...)
	for _, m := range []*Machine{m1, m2} {
		m.receive(r.byID[rm], r.byID[addB], r.byID[p1], r.byID[p2])
	}

	if !holds(m1, b1, b2) || !holds(m2, b1, b2) {
		t.Fatalf("the fork should be settled and both branches accepted: m1 holds b2=%v, m2 holds b1=%v\n%s",
			holds(m1, b2), holds(m2, b1), describe(r.entries()))
	}

	for i := 0; i < 2; i++ {
		m1.receive(m2.offer()...)
		m2.receive(m1.offer()...)
	}
	want := final.resolve(r.entries())
	if !sameState(m1.State(), m2.State()) {
		t.Fatalf("machines disagree after exchanging everything: %v / %v (the log resolves to %v)",
			m1.State().Members, m2.State().Members, want.Members)
	}
	if !sameState(m1.State(), want) {
		t.Fatalf("the machines disagree with the log: %v / %v (want %v)",
			m1.State().Members, m2.State().Members, want.Members)
	}
}

func TestAForkSignedAfterReadmissionWaitsForANewRemoval(t *testing.T) {
	t.Parallel()
	r, h0 := threeAdmins(t)
	rm := r.remove("A", "B", h0...)
	rm2 := r.remove("C", "B", append(h0, rm)...)
	addB := r.add("A", "B", append(h0, rm, rm2)...)
	p1 := r.admin("A", "B", append(h0, rm, rm2, addB)...)
	p2 := r.admin("C", "B", append(h0, rm, rm2, addB, p1)...)
	base := append(h0, rm, rm2, addB, p1, p2)
	lastB := r.last["B"]
	b1 := r.add("B", "D", base...)
	b2 := r.fork("B", lastB.Seq+1, lastB.ID, kAdd, "E", base...)
	m1 := machineWith(r.entries(base...))
	m1.receive(r.byID[b1], r.byID[b2])
	m2 := machineWith(r.entries(base...))
	m2.receive(r.byID[b2], r.byID[b1])
	if !holds(m1, b1) || holds(m1, b2) || !holds(m2, b2) || holds(m2, b1) {
		t.Fatalf("a fork of the new period was settled by the earlier removal: m1 holds b2=%v, m2 holds b1=%v", holds(m1, b2), holds(m2, b1))
	}
}

func TestAForkThatCompletesAPendingRemovalIsSettledByIt(t *testing.T) {
	t.Parallel()
	r, h0 := threeAdmins(t)
	rmA := r.remove("A", "B", h0...)
	seen := append(append([]string(nil), h0...), rmA)
	lastB := r.last["B"]
	b1 := r.add("B", "D", seen...)
	b2 := r.fork("B", lastB.Seq+1, lastB.ID, kAdd, "E", seen...)
	m1 := machineWith(r.entries(seen...))
	m1.receive(r.byID[b1], r.byID[b2])
	m2 := machineWith(r.entries(seen...))
	m2.receive(r.byID[b2], r.byID[b1])
	for i, m := range []*Machine{m1, m2} {
		st := m.State()
		if !holds(m, b1, b2) || slices.Contains(st.Admins, "B") {
			t.Fatalf("machine %d: holds b1=%v b2=%v, admins %v", i+1, holds(m, b1), holds(m, b2), st.Admins)
		}
	}
	if !sameState(m1.State(), m2.State()) {
		t.Fatalf("machines disagree: %v / %v", m1.State().Members, m2.State().Members)
	}
}

func TestALateVoteForAnOldRemovalDoesNotSettleANewFork(t *testing.T) {
	t.Parallel()
	r, h0 := threeAdmins(t)
	r.admin("A", "D", h0...)
	r.admin("C", "D", r.all()...)
	h1 := r.all()
	rm1 := r.remove("A", "B", h1...)
	rm2 := r.remove("C", "B", append(h1, rm1)...)
	addB := r.add("A", "B", append(h1, rm1, rm2)...)
	p1 := r.admin("A", "B", append(h1, rm1, rm2, addB)...)
	p2 := r.admin("C", "B", append(h1, rm1, rm2, addB, p1)...)
	base := append(append([]string(nil), h1...), rm1, rm2, addB, p1, p2)
	lastB := r.last["B"]
	b1 := r.add("B", "F", base...)
	b2 := r.fork("B", lastB.Seq+1, lastB.ID, kAdd, "G", base...)
	late := r.remove("D", "B", h1...)
	m1 := machineWith(r.entries(base...))
	m1.receive(r.byID[b1], r.byID[b2], r.byID[late])
	m2 := machineWith(r.entries(base...))
	m2.receive(r.byID[b2], r.byID[b1], r.byID[late])
	if !holds(m1, b1) || holds(m1, b2) || !holds(m2, b2) || holds(m2, b1) {
		t.Fatalf("the old removal's late vote settled a new fork: m1 holds b2=%v, m2 holds b1=%v", holds(m1, b2), holds(m2, b1))
	}
}
