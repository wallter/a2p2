package members

import "testing"

// Hunt: a fork is settled when its key is removed as an admin — machine
// rule 4, FINDINGS rule 11: "Once the forking key has been removed as an
// admin, a machine accepts both branches and rule 9 decides." The machine
// only settles while the key is not an admin in the candidate state, so a
// re-admission and re-promotion of the key that arrives in the same batch
// as the removal keeps the fork open for ever: the re-admission names both
// branches (an add that sees the removal complete must hold the fork
// evidence), it is refused on each machine, but the refused entries are in
// the candidate, they re-promote the key, and no machine ever settles. Two
// machines that saw the branches in opposite orders then disagree on the
// member list after exchanging everything.
//
// Requirements: T9, D6
func TestForkSettledWhenRemovedAsAdminThoughRePromotedInOneBatch(t *testing.T) {
	r, h0 := threeAdmins(t) // A, B, C admins; P member
	lastB := r.last["B"]
	b1 := r.add("B", "D", h0...)                               // B's branch 1: adds D
	b2 := r.fork("B", lastB.Seq+1, lastB.ID, kAdd, "E", h0...) // B's branch 2: adds E
	// Two machines saw the fork in opposite orders: each kept its branch.
	m1 := machineWith(r.entries(h0...))
	m1.receive(r.byID[b1], r.byID[b2])
	m2 := machineWith(r.entries(h0...))
	m2.receive(r.byID[b2], r.byID[b1])
	if !holds(m1, b1) || holds(m1, b2) || !holds(m2, b2) || holds(m2, b1) {
		t.Fatalf("the first branch seen should be kept: %v / %v", m1.State().Members, m2.State().Members)
	}
	// A removes B having seen b1: the fork counts as B's own vote (rule 12),
	// so A's vote completes the removal of B as an admin. A then adds B
	// back — an add that sees the removal complete names both branches, as
	// the log index allows — and A and C make B an admin again. The whole
	// chain reaches both machines in the one batch with the removal.
	rm := r.remove("A", "B", append(h0, b1)...)
	addB := r.add("A", "B", append(h0, rm, b1, b2)...)
	p1 := r.admin("A", "B", append(h0, rm, addB)...)
	p2 := r.admin("C", "B", append(h0, rm, addB)...)
	for _, m := range []*Machine{m1, m2} {
		m.receive(r.byID[rm], r.byID[addB], r.byID[p1], r.byID[p2])
	}
	// B was removed as an admin: both machines settle the fork and take the
	// other branch.
	if !holds(m1, b1, b2) || !holds(m2, b1, b2) {
		t.Fatalf("the fork should be settled and both branches accepted: m1 holds b2=%v, m2 holds b1=%v\n%s",
			holds(m1, b2), holds(m2, b1), describe(r.entries()))
	}
	// Everything is exchanged; the machines agree, and agree with what the
	// whole log resolves to: the branch the remover had seen stands (D is a
	// member), the other does not (E is not), and B is admin again.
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

// A fork an admin signs after it was removed and made an admin again (both
// entries had seen the removal) belongs to its new period: that earlier
// removal does not settle it, so each machine keeps the branch it saw
// first until the key is removed again.
//
// Requirements: T9, D6
func TestAForkSignedAfterReadmissionWaitsForANewRemoval(t *testing.T) {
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
