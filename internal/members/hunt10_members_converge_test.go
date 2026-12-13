package members

import (
	"slices"
	"testing"
)

// Two admins forked at once (B and C), and A removes B naming only the
// branches A kept. A machine that kept C's other branch refuses that
// removal while C's fork is open, and settles B's fork meanwhile, as the
// machine that accepted the removal does (the tenth hunt asked it not
// to; declined: that would change the model-checked resolver and bring
// the two no closer). What must hold is that once C's
// fork is settled too -- A and D remove C -- and the machines have
// exchanged everything, they agree (P1 after settlement).
func TestTwoForksAtOnceSettleToOneState(t *testing.T) {
	r, _ := threeAdmins(t)
	r.admin("A", "D", r.all()...)
	r.admin("B", "D", r.all()...)
	h0 := r.all()
	lastB := r.last["B"]
	b1 := r.add("B", "X", h0...)
	b2 := r.fork("B", lastB.Seq+1, lastB.ID, kAdd, "Y", h0...)
	c1 := r.add("C", "Z", h0...)
	c2 := r.put(entry{Author: "C", Seq: 1, Kind: kAdd, Target: "W", Parents: h0})
	p1 := machineWith(r.entries(h0...))
	p1.receive(r.byID[b1], r.byID[c1], r.byID[b2], r.byID[c2])
	p2 := machineWith(r.entries(h0...))
	p2.receive(r.byID[b2], r.byID[c2], r.byID[b1], r.byID[c1])
	rmB := r.remove("A", "B", idsOf(p1.entries())...)
	p1.receive(r.byID[rmB])
	p2.receive(p1.offer()...)
	// A and D remove C, from what p1 holds.
	rmC1 := r.remove("A", "C", idsOf(p1.entries())...)
	p1.receive(r.byID[rmC1])
	rmC2 := r.remove("D", "C", idsOf(p1.entries())...)
	p1.receive(r.byID[rmC2])
	for range 4 {
		p2.receive(p1.offer()...)
		p1.receive(p2.offer()...)
	}
	s1, s2 := p1.State(), p2.State()
	if !slices.Equal(s1.Members, s2.Members) || !slices.Equal(s1.Admins, s2.Admins) {
		t.Fatalf("after both forks settled: p1 %v %v, p2 %v %v", s1.Members, s1.Admins, s2.Members, s2.Admins)
	}
	t.Logf("both: members %v admins %v", s1.Members, s1.Admins)
}
