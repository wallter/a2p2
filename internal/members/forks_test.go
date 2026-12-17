package members

import (
	"math/rand"
	"reflect"
	"testing"
)

// fork signs an entry by author at seq, continuing from prev, as a stolen
// key or a restored backup would: a second entry at a position the author
// has already used.
func (r *room) fork(author string, seq int64, prev string, kind entryKind, target string, parents ...string) string {
	e := newEntry(entry{Author: author, Seq: seq, Prev: prev, Kind: kind, Target: target, Parents: uniq(append(parents, prev))})
	r.byID[e.ID] = e
	return e.ID
}

// machineWith returns a machine for the room of the create entry in es
// (the test room's create if es has none), having received es.
func machineWith(es []entry) *Machine {
	root := newEntry(entry{Author: "A", Seq: 1, Kind: kCreate})
	for _, e := range es {
		if e.Kind == kCreate {
			root = e
			break
		}
	}
	m := newMachine(final, root)
	m.receive(es...)
	return m
}

func sameState(a, b State) bool {
	return reflect.DeepEqual(a.Members, b.Members) && reflect.DeepEqual(a.Admins, b.Admins) && reflect.DeepEqual(a.Admitted, b.Admitted) && reflect.DeepEqual(a.Permissions, b.Permissions) && reflect.DeepEqual(a.Effects, b.Effects)
}

// Attack 2: the creator's key is stolen and the thief forks from the room's
// first entry, building another history (make X an admin, then remove
// everyone). Every machine that holds the honest entry at that position
// refuses the fork and keeps evidence; a machine admitted honestly
// afterwards receives the honest prefix from its admitter first.
//
// Requirements: T9, T5
func TestStolenCreatorKeyForkFromFirstEntryIsRefusedByEveryMember(t *testing.T) {
	r, h0 := threeAdmins(t)
	honest := r.entries(h0...)
	f2 := r.fork("A", 2, r.root, kAdmin, "X", r.root)
	f3 := r.fork("A", 3, f2, kRemove, "B", f2)
	fx := r.next("X", kRemove, "P", f2)
	forged := []entry{r.byID[f2], r.byID[f3], r.byID[fx]}
	want := final.resolve(honest)
	var machines []*Machine
	for range []string{"B", "C", "P"} {
		m := machineWith(honest)
		m.receive(forged...)
		if !sameState(m.State(), want) {
			t.Fatalf("a member was fooled: %v", m.State().Admins)
		}
		if len(m.Evidence()) == 0 {
			t.Fatal("no fork evidence kept")
		}
		machines = append(machines, m)
	}
	// B admits D; D's machine receives what B offers, honest entries first.
	addD := r.add("B", "D", h0...)
	machines[0].receive(r.byID[addD])
	d := machineWith(machines[0].offer())
	if st := d.State(); !st.members["D"] || st.admins["X"] {
		t.Fatalf("new member fooled: admins %v members %v", st.Admins, st.Members)
	}
	// Only a machine holding nothing but the create entry can be fooled,
	// and no member is in that position.
	lone := machineWith([]entry{r.byID[r.root]})
	lone.receive(forged...)
	if !lone.State().admins["X"] {
		t.Fatal("expected a machine with only the create entry to take the fork")
	}
}

// Attack 2, later position: the creator added D, then made B an admin. D
// was offline and has only its own admission when the thief forks the
// creator's chain at the next position, where the creator was still the
// only admin. D is fooled and then refuses the honest history. B's and C's
// roles rest on the creator's entries from that position on, so their
// removal of A takes effect on every machine holding the room but does not
// settle the fork: D stays on the other branch and rejoins under a new key.
//
// Requirements: T9, T5
func TestForkInsideSoleAdminPeriodFoolsOnlyMachinesMissingThatEntry(t *testing.T) {
	r := newRoom(t, "A")
	addD := r.add("A", "D")
	dView := r.entries(addD)
	r.admin("A", "B", r.all()...)
	r.admin("A", "C", r.all()...)
	r.admin("B", "C", r.all()...)
	honestIDs := r.all()
	f := r.fork("A", 3, addD, kAdmin, "X", addD)
	fy := r.next("X", kAdd, "Y", f)
	d := machineWith(dView)
	d.receive(r.byID[f], r.byID[fy])
	if !d.State().admins["X"] {
		t.Fatal("expected D to be fooled")
	}
	honest := r.entries(honestIDs...)
	b := machineWith(honest)
	d.receive(honest...)
	if !d.State().admins["X"] {
		t.Fatal("D should still hold its first branch")
	}
	rb := r.remove("B", "A", honestIDs...)
	rc := r.remove("C", "A", honestIDs...)
	b.receive(r.byID[rb], r.byID[rc])
	b.receive(d.offer()...)
	d.receive(b.offer()...)
	sb, sd := b.State(), d.State()
	wantList(t, "admins", sb.Admins, "B", "C")
	wantList(t, "members", sb.Members, "B", "C", "D")
	if !sd.admins["X"] || sd.admins["B"] {
		t.Fatalf("D left its branch: admins %v", sd.Admins)
	}
	wantReason(t, final.resolve(r.entries()), rb, ReasonForkBranch)
}

// Attack 6 and sol's third counterexample: B is restored from an old
// backup and signs a second entry at a position it had already used (no
// malice). Machines that saw different branches first disagree; when A and
// C remove B, each having seen a different branch, neither branch stands
// from the fork point on, both grants lose effect, and every machine
// agrees.
//
// Requirements: T9, D6
func TestBackupRestoreForkIsSettledByRemovalOfTheForkingAdmin(t *testing.T) {
	r, h0 := threeAdmins(t)
	lastB := r.last["B"]
	addD := r.add("B", "D", h0...)
	addE := r.fork("B", lastB.Seq+1, lastB.ID, kAdd, "E", h0...)
	p1 := machineWith(r.entries(h0...))
	p2 := machineWith(r.entries(h0...))
	p1.receive(r.byID[addD], r.byID[addE])
	p2.receive(r.byID[addE], r.byID[addD])
	if s1, s2 := p1.State(), p2.State(); !s1.members["D"] || s1.members["E"] || !s2.members["E"] || s2.members["D"] {
		t.Fatalf("expected first-seen branches: %v / %v", s1.Members, s2.Members)
	}
	ra := r.remove("A", "B", append(h0, addD)...)
	rc := r.remove("C", "B", append(h0, addE)...)
	for _, m := range []*Machine{p1, p2} {
		m.receive(r.byID[ra], r.byID[rc])
	}
	p1.receive(p2.offer()...)
	p2.receive(p1.offer()...)
	s1, s2 := p1.State(), p2.State()
	if !sameState(s1, s2) {
		t.Fatalf("not settled: %v/%v vs %v/%v", s1.Admins, s1.Members, s2.Admins, s2.Members)
	}
	wantList(t, "admins", s1.Admins, "A", "C")
	wantList(t, "members", s1.Members, "A", "C", "P")
	wantReason(t, s1, addD, ReasonAfterCut)
	wantReason(t, s1, addE, ReasonAfterCut)
}

// C7 and known gap 1, closed by rule 12: in a room of two admins, B is
// restored from a backup and signs a second entry at a position it had
// used. Machines that saw different branches first disagree until A, holding
// both branches, removes B: the fork counts as B's own vote, so A's vote
// completes the removal and every machine reaches the same state.
//
// Requirements: T9, D6
func TestForkInTwoAdminRoomIsSettledByTheOtherAdminAlone(t *testing.T) {
	r, h1, addD, addE := twoAdminFork(t)
	p1, p2 := machineWith(r.entries(h1...)), machineWith(r.entries(h1...))
	p1.receive(r.byID[addD], r.byID[addE])
	p2.receive(r.byID[addE], r.byID[addD])
	if s1, s2 := p1.State(), p2.State(); !s1.members["D"] || !s2.members["E"] {
		t.Fatalf("expected first-seen branches: %v / %v", s1.Members, s2.Members)
	}
	ra := r.remove("A", "B", append(h1, addD)...)
	p1.receive(r.byID[ra])
	p2.receive(r.byID[ra])
	p1.receive(p2.offer()...)
	p2.receive(p1.offer()...)
	s1, s2 := p1.State(), p2.State()
	if !sameState(s1, s2) {
		t.Fatalf("not settled: %v/%v vs %v/%v", s1.Admins, s1.Members, s2.Admins, s2.Members)
	}
	wantList(t, "admins", s1.Admins, "A")
	wantApplied(t, s1, ra)
}

// twoAdminFork builds A and B as admins, B's add of P, then B's add of D
// and, at the same position from a restored backup, B's add of E.
func twoAdminFork(t *testing.T) (r *room, h1 []string, addD, addE string) {
	r = newRoom(t, "A")
	r.admin("A", "B")
	lastB := r.next("B", kAdd, "P", r.all()...)
	h1 = r.all()
	addD = r.add("B", "D", h1...)
	addE = r.fork("B", 2, lastB, kAdd, "E", h1...)
	return r, h1, addD, addE
}

// Rule 12, what stands: when a single remover settles a fork, the branch it
// had seen take effect stands and the other branch does not; a remover
// that had seen both sees neither take effect, so neither stands.
//
// Requirements: T9, D6
func TestForkSettledByOneRemoverKeepsTheBranchItHadSeen(t *testing.T) {
	r, h1, addD, addE := twoAdminFork(t)
	ra := r.remove("A", "B", append(h1, addD)...)
	st := r.state(final)
	wantApplied(t, st, ra)
	wantApplied(t, st, addD)
	wantReason(t, st, addE, ReasonAfterCut)
	wantList(t, "members", st.Members, "A", "D", "P")

	r, h1, addD, addE = twoAdminFork(t)
	r.remove("A", "B", append(h1, addD, addE)...)
	st = r.state(final)
	wantReason(t, st, addD, ReasonAfterCut)
	wantReason(t, st, addE, ReasonAfterCut)
	wantList(t, "members", st.Members, "A", "P")
}

// Rule 12 needs two different entries signed by one key at one position.
// Entries by different keys at the same position, or one entry offered
// twice, are not a fork, and A's vote to remove B still needs a second.
//
// Requirements: T9
func TestForkEvidenceNeedsTwoEntriesByOneKeyAtOnePosition(t *testing.T) {
	r := newRoom(t, "A")
	r.admin("A", "B")
	addP := r.add("B", "P", r.all()...) // B#1
	addQ := r.add("A", "Q", r.all()...) // A#3
	r.add("B", "D", r.all()...)         // B#2, as A#2 is
	ra := r.remove("A", "B", r.all()...)
	es := r.entries(r.all()...)
	es = append(es, r.byID[addP], r.byID[addQ], r.byID[ra])
	st := final.resolve(es)
	wantReason(t, st, ra, ReasonNeedsSecond)
	wantList(t, "admins", st.Admins, "A", "B")
}

// Rule 12 counts only forks by an admin. M is a member that one admin
// voted to make an admin, a vote still waiting for a second admin, so M
// is not an admin anywhere but has seen a grant naming it. Its fork
// changes nothing: both entries are taken at once (machine rule 5) and
// an admin's entry that had seen one of them applies on every machine.
//
// Requirements: T9, D6
func TestForkByMemberWhoIsNotAnAdminChangesNothing(t *testing.T) {
	r := newRoom(t, "A")
	r.admin("A", "B")
	r.add("A", "M", r.all()...)
	r.admin("A", "M", r.all()...)
	h0 := r.all()
	m1 := r.add("M", "X", h0...)
	m2 := r.put(entry{Author: "M", Seq: 1, Kind: kAdd, Target: "Y", Parents: h0})
	ab := r.add("A", "Z", append(h0, m2)...)
	p1, p2 := machineWith(r.entries(h0...)), machineWith(r.entries(h0...))
	p1.receive(r.byID[m1], r.byID[m2], r.byID[ab])
	p2.receive(r.byID[m2], r.byID[m1], r.byID[ab])
	s1, s2 := p1.State(), p2.State()
	if !sameState(s1, s2) || !s1.members["Z"] {
		t.Fatalf("a member's fork split the machines: %v vs %v", s1.Members, s2.Members)
	}
	wantList(t, "admins", s1.Admins, "A", "B")
	wantReason(t, s1, m1, ReasonNotAdmin)
}

// Machine rule 4 asks what the first entry had seen, not what the machine
// holds: the machine holds a grant naming K, still waiting for a second
// admin, but K's first entry names parents that do not lead to it, so it
// is invalid.
//
// Requirements: T9, A4
func TestAFirstEntryThatHadNotSeenTheGrantNamingItsKeyIsInvalid(t *testing.T) {
	r := newRoom(t, "A")
	r.admin("A", "B")
	r.add("A", "K", r.all()...)
	h0 := r.all()
	g := r.admin("A", "K", h0...)
	k1 := r.put(entry{Author: "K", Seq: 1, Kind: kAdd, Target: "Y", Parents: h0})
	m := machineWith(r.entries(g))
	m.receive(r.byID[k1])
	if m.invalid[k1] != ReasonNoAdminGrant {
		t.Fatalf("K's first entry: invalid %q, want %q", m.invalid[k1], ReasonNoAdminGrant)
	}
	wantReason(t, m.State(), g, ReasonNeedsSecond)
}

// The grant need not be a direct parent: K's first entry names only
// another admin's entry that had seen the grant, and it is accepted
// while the promotion still waits for a second admin. It has no effect.
//
// Requirements: T9, A4
func TestAFirstEntryThatSawTheGrantThroughAnAncestorIsAccepted(t *testing.T) {
	r := newRoom(t, "A")
	r.admin("A", "B")
	r.add("A", "K", r.all()...)
	g := r.admin("A", "K", r.all()...)
	x := r.add("B", "Z", g)
	k1 := r.put(entry{Author: "K", Seq: 1, Kind: kAdd, Target: "Y", Parents: []string{x}})
	m := machineWith(r.entries(x))
	m.receive(r.byID[k1])
	if _, ok := m.set[k1]; !ok {
		t.Fatalf("K's first entry was not accepted: invalid %q", m.invalid[k1])
	}
	st := m.State()
	wantReason(t, st, g, ReasonNeedsSecond)
	wantReason(t, st, k1, ReasonNotAdmin)
}

// A key never named in an admin grant, and not the room's creator, can
// sign nothing with effect: its first entry is invalid (machine rule 4),
// and so is every entry continuing or depending on it, on every machine
// whatever the order. The room still works.
//
// Requirements: T9, A4
func TestEntriesOfAKeyNeverMadeAnAdminAreInvalid(t *testing.T) {
	r := newRoom(t, "A")
	r.admin("A", "B")
	r.add("A", "M", r.all()...)
	h0 := r.all()
	m1 := r.add("M", "X", h0...)
	m2 := r.put(entry{Author: "M", Seq: 1, Kind: kAdd, Target: "Y", Parents: h0})
	m3 := r.add("M", "W", m1)
	ab := r.add("A", "Z", h0...)
	p1, p2 := machineWith(r.entries(h0...)), machineWith(r.entries(h0...))
	p1.receive(r.byID[m1], r.byID[m2], r.byID[m3], r.byID[ab])
	p2.receive(r.byID[ab], r.byID[m3], r.byID[m2], r.byID[m1])
	for _, p := range []*Machine{p1, p2} {
		if p.invalid[m1] != ReasonNoAdminGrant || p.invalid[m2] != ReasonNoAdminGrant || p.invalid[m3] != ReasonInvalidParent {
			t.Fatalf("got %q %q %q", p.invalid[m1], p.invalid[m2], p.invalid[m3])
		}
		if len(p.Evidence()) != 0 {
			t.Fatal("an invalid entry made fork evidence")
		}
	}
	s1, s2 := p1.State(), p2.State()
	if !sameState(s1, s2) || !s1.members["Z"] {
		t.Fatalf("machines disagree or the add did not apply: %v vs %v", s1.Members, s2.Members)
	}
}

// A fork is settled for good by the removal of its author: once the
// forking admin is added back and made an admin again, its new grants
// count, although they continue a chain that once forked.
//
// Requirements: T9, D6
func TestReadmittedAdminAfterSettledForkCanGrantAgain(t *testing.T) {
	r, h0 := threeAdmins(t)
	lastB := r.last["B"]
	addD := r.add("B", "D", h0...)
	addE := r.fork("B", lastB.Seq+1, lastB.ID, kAdd, "E", h0...)
	r.remove("A", "B", append(h0, addD)...)
	r.remove("C", "B", append(h0, addE)...)
	r.add("A", "B", r.all()...)
	r.admin("A", "B", r.all()...)
	r.admin("C", "B", r.all()...)
	addF := r.add("B", "F", r.all()...)
	st := r.state(final)
	wantApplied(t, st, addF)
	wantList(t, "admins", st.Admins, "A", "B", "C")
	wantList(t, "members", st.Members, "A", "B", "C", "F", "P")
}

// Found by the deep fork search: A, the only admin, added B, removed it,
// then made it an admin again; A and B made C an admin. A's restored
// backup re-signs A's second position, making B an admin there, and B
// votes to remove A. B's role rests on A's entries from that position on,
// so its vote does not pair with the fork evidence: the fork stays open,
// and on machines holding the room C's promotion stands and B's removal of
// A waits for a second admin. (Before that rule B settled the fork, and
// B's earlier removal, which C's promotion had seen as a member's removal,
// counted as an admin's because the backup's grant was concurrent with it.)
//
// Requirements: T9, D6
func TestForkTurningAnEarlierRemovalIntoAnAdminRemovalKeepsLaterGrants(t *testing.T) {
	r := newRoom(t, "A")
	e1 := r.add("A", "B")
	e2 := r.remove("A", "B", r.all()...)
	e3 := r.admin("A", "B", r.all()...)
	e4 := r.admin("A", "C", r.all()...)
	e5 := r.next("B", kAdmin, "C", r.root, e1, e2, e3)
	honest := r.all()
	f := r.fork("A", 2, r.root, kAdmin, "B", r.root)
	rb := r.remove("B", "A", r.root, e1, e2, e3, e4, e5)
	wantReason(t, r.state(final), rb, ReasonForkBranch)
	st := agreeFromRoom(t, r, honest, f, rb)
	wantApplied(t, st, e5)
	wantReason(t, st, rb, ReasonNeedsSecond)
	wantList(t, "admins", st.Admins, "A", "B", "C")
}

// Limit (known gap 4, removal form), found by the deep seeded search: B
// forked and A and C removed it. B, not yet knowing, votes to remove D;
// the vote has no effect (rule 12). A stolen A key seconds it, claiming not
// to have seen C's vote, then votes again to remove B having seen B's vote
// take effect: D is removed. As in gap 4 the same entries arise honestly
// (A seconded B's vote in good faith, then removed B), so no rule can
// refuse it; it needs B's signature from before its removal.
//
// Requirements: T9, D6
func TestStolenKeyCanSecondAForkingKeysVoidedRemovalAndThenJoinTheRemoval(t *testing.T) {
	r, _ := threeAdmins(t)
	r.admin("A", "D", r.all()...)
	r.admin("B", "D", r.all()...)
	h0 := r.all()
	lastB := r.last["B"]
	addD := r.add("B", "D", h0...)
	addE := r.fork("B", lastB.Seq+1, lastB.ID, kAdd, "E", h0...)
	r.remove("C", "B", append(h0, addE)...)
	ra := r.remove("A", "B", append(h0, addD)...)
	rbD := r.remove("B", "D", append(h0, addD, ra)...)
	wantReason(t, r.state(final), rbD, ReasonFork)
	r.remove("A", "D", append(h0, addD, ra, rbD)...)
	r.remove("A", "B", append(h0, addD, ra, rbD)...)
	if r.state(final).admins["D"] {
		t.Fatal("the limit no longer holds: update known gap 4 and atRest")
	}
	t.Skip("KNOWN GAP 4: one key can second a removed admin's voided vote and then revive it by joining the removal")
}

func holds(m *Machine, ids ...string) bool {
	for _, id := range ids {
		if _, ok := m.set[id]; !ok {
			return false
		}
	}
	return true
}

// Two independent forks: B and C, both admins of four, each sign a second
// entry at a position they had used. One open fork does not hold back the
// other's settlement: once a removal of B arrives, every machine takes
// both of B's branches and the removal whatever the state of C's fork, and
// then likewise for C, in either order. Each remover had not yet received
// the other fork. (A removal that names one branch of the other, still
// open fork waits on machines holding that fork's other branch, like every
// entry depending on a refused one, and is taken once that fork settles:
// TestSettlingRemovalThatNamesAnotherOpenForkWaitsForIt.)
//
// Requirements: T9, D6
func TestOneOpenForkDoesNotHoldBackSettlingAnother(t *testing.T) {
	for _, bFirst := range []bool{true, false} {
		r, _ := threeAdmins(t)
		r.admin("A", "D", r.all()...)
		r.admin("B", "D", r.all()...)
		h0 := r.all()
		lastB, lastC := r.last["B"], r.last["C"]
		b1 := r.add("B", "X", h0...)
		b2 := r.fork("B", lastB.Seq+1, lastB.ID, kAdd, "Y", h0...)
		var c1, c2 string
		if lastC.ID == "" {
			c1 = r.add("C", "Z", h0...)
			c2 = r.put(entry{Author: "C", Seq: 1, Kind: kAdd, Target: "W", Parents: h0})
		} else {
			c1 = r.add("C", "Z", h0...)
			c2 = r.fork("C", lastC.Seq+1, lastC.ID, kAdd, "W", h0...)
		}
		p1, p2 := machineWith(r.entries(h0...)), machineWith(r.entries(h0...))
		p1.receive(r.byID[b1], r.byID[c1], r.byID[b2], r.byID[c2])
		p2.receive(r.byID[b2], r.byID[c2], r.byID[b1], r.byID[c1])
		rmB := r.remove("A", "B", append(h0, b1)...)
		rmC := r.remove("D", "C", append(h0, c2)...)
		first, second := rmB, rmC
		firstFork, secondFork := []string{b1, b2}, []string{c1, c2}
		if !bFirst {
			first, second = rmC, rmB
			firstFork, secondFork = secondFork, firstFork
		}
		for _, m := range []*Machine{p1, p2} {
			m.receive(r.byID[first])
		}
		p1.receive(p2.offer()...)
		p2.receive(p1.offer()...)
		for i, m := range []*Machine{p1, p2} {
			if !holds(m, firstFork...) || !holds(m, first) {
				t.Fatalf("bFirst=%v machine %d: first fork not settled while the other is open", bFirst, i+1)
			}
			if holds(m, secondFork...) {
				t.Fatalf("bFirst=%v machine %d: second fork accepted before its removal", bFirst, i+1)
			}
		}
		for _, m := range []*Machine{p1, p2} {
			m.receive(r.byID[second])
		}
		p1.receive(p2.offer()...)
		p2.receive(p1.offer()...)
		if !holds(p1, secondFork...) || !holds(p2, secondFork...) || !sameState(p1.State(), p2.State()) {
			t.Fatalf("bFirst=%v: not settled: %v / %v", bFirst, p1.State().Members, p2.State().Members)
		}
		wantList(t, "admins", p1.State().Admins, "A", "D")
	}
}

// The rule the design states: an admin signs a settling removal naming as
// parents only entries it has accepted, never the branch it refused. Then
// the branch it had accepted stands and the other does not. A signer that
// names both branches sees neither take effect, so neither stands.
//
// Requirements: T9, D6
func TestSettlingRemovalNamesOnlyAcceptedEntries(t *testing.T) {
	r, h1, addD, addE := twoAdminFork(t)
	a := machineWith(r.entries(h1...))
	a.receive(r.byID[addD], r.byID[addE])
	if !holds(a, addD) || holds(a, addE) {
		t.Fatal("expected A to accept D's branch and refuse E's")
	}
	rm := r.remove("A", "B", idsOf(a.entries())...)
	a.receive(r.byID[rm])
	other := machineWith(r.entries(h1...))
	other.receive(r.byID[addE], r.byID[addD])
	other.receive(a.offer()...)
	for _, m := range []*Machine{a, other} {
		st := m.State()
		wantApplied(t, st, addD)
		wantReason(t, st, addE, ReasonAfterCut)
		wantList(t, "members", st.Members, "A", "D", "P")
	}

	r, h1, addD, addE = twoAdminFork(t)
	r.remove("A", "B", append(h1, addD, addE)...)
	st := r.state(final)
	wantReason(t, st, addD, ReasonAfterCut)
	wantReason(t, st, addE, ReasonAfterCut)
	wantList(t, "members", st.Members, "A", "P")
}

// A removal of B signed by A, which had accepted B's first branch and C's
// first branch, names C's first branch as a parent. A machine that holds
// C's other branch refuses it until C's fork is settled, then takes both
// forks; every machine ends in the same state.
//
// Requirements: T9, D6
func TestSettlingRemovalThatNamesAnotherOpenForkWaitsForIt(t *testing.T) {
	r, _ := threeAdmins(t)
	r.admin("A", "D", r.all()...)
	r.admin("B", "D", r.all()...)
	h0 := r.all()
	lastB := r.last["B"]
	b1 := r.add("B", "X", h0...)
	b2 := r.fork("B", lastB.Seq+1, lastB.ID, kAdd, "Y", h0...)
	c1 := r.add("C", "Z", h0...)
	c2 := r.put(entry{Author: "C", Seq: 1, Kind: kAdd, Target: "W", Parents: h0})
	p1, p2 := machineWith(r.entries(h0...)), machineWith(r.entries(h0...))
	p1.receive(r.byID[b1], r.byID[c1], r.byID[b2], r.byID[c2])
	p2.receive(r.byID[b2], r.byID[c2], r.byID[b1], r.byID[c1])
	rmB := r.remove("A", "B", idsOf(p1.entries())...)
	p1.receive(r.byID[rmB])
	p2.receive(p1.offer()...)
	if holds(p2, rmB) {
		t.Fatal("expected the removal to wait on a machine holding C's other branch")
	}
	rmC := r.remove("D", "C", idsOf(p2.entries())...)
	p2.receive(r.byID[rmC])
	p1.receive(p2.offer()...)
	p2.receive(p1.offer()...)
	if !holds(p1, b1, b2, c1, c2, rmB, rmC) || !holds(p2, b1, b2, c1, c2, rmB, rmC) || !sameState(p1.State(), p2.State()) {
		t.Fatalf("not settled: %v / %v", p1.State().Members, p2.State().Members)
	}
	wantList(t, "admins", p1.State().Admins, "A", "D")
}

// soleAdminFork builds the room of threeAdmins (or, with two, A and B as
// admins, B's add of P and A's add of Q), then A's second entry at its
// position 2, where A was the only admin: a grant of admin to X. Every
// other admin's role rests on A's entries from position 2 on.
func soleAdminFork(t *testing.T, admins int) (r *room, honest []string, f string) {
	if admins == 3 {
		r, honest = threeAdmins(t)
	} else {
		r = newRoom(t, "A")
		r.admin("A", "B")
		r.add("B", "P", r.all()...)
		r.add("A", "Q", r.all()...)
		honest = r.all()
	}
	f = r.fork("A", 2, r.root, kAdmin, "X", r.root)
	return r, honest, f
}

// agreeFromRoom gives machines that hold the room's honest entries the
// other entries in 40 shuffled orders, checks they all reach the same
// state, the resolution of the entries they accept, and returns it.
func agreeFromRoom(t *testing.T, r *room, honest []string, rest ...string) State {
	t.Helper()
	rng := rand.New(rand.NewSource(7))
	var want State
	for k := 0; k < 40; k++ {
		m := machineWith(r.entries(honest...))
		ids := append([]string(nil), rest...)
		rng.Shuffle(len(ids), func(i, j int) { ids[i], ids[j] = ids[j], ids[i] })
		for _, id := range ids {
			m.receive(r.byID[id])
		}
		st := m.State()
		if got := final.resolve(m.entries()); !sameState(st, got) {
			t.Fatalf("order %d: the machine's state is not the resolution of what it accepted", k)
		}
		if k == 0 {
			want = st
		} else if !sameState(st, want) {
			t.Fatalf("order %d: admins %v members %v, first order admins %v members %v", k, st.Admins, st.Members, want.Admins, want.Members)
		}
	}
	return want
}

// wantStillRefused checks that a machine holding the room's honest
// entries, having received the others, still refuses the competing entry
// f as a fork: the votes took effect or wait, but nothing settled it.
func wantStillRefused(t *testing.T, r *room, honest []string, f string, rest ...string) {
	t.Helper()
	m := machineWith(r.entries(honest...))
	for _, id := range append([]string{f}, rest...) {
		m.receive(r.byID[id])
	}
	if _, ok := m.refused[f]; !ok || holds(m, f) {
		t.Fatalf("entry %s was accepted: the fork was settled", f)
	}
	if len(m.open) == 0 {
		t.Fatal("no open fork")
	}
}

// Rule 12 with a removal vote whose author's admin role rests on the
// forking key's entries at or after the fork: A signed two entries at the
// position where it was the only admin, and X, made an admin by the second,
// votes to remove A. The vote counts only within that branch: it is not
// a vote with the fork evidence, so A is not removed, the fork is not
// settled, and machines holding the room keep its admins.
//
// Requirements: T9, D6
func TestAVoteWhoseRoleRestsOnAForkedBranchDoesNotPairWithTheEvidence(t *testing.T) {
	for _, n := range []int{2, 3} {
		r, honest, f := soleAdminFork(t, n)
		rx := r.next("X", kRemove, "A", f)
		wantReason(t, final.resolve(r.entries()), rx, ReasonForkBranch)
		st := agreeFromRoom(t, r, honest, f, rx)
		want := final.resolve(r.entries(honest...))
		if !sameState(st, want) {
			t.Fatalf("%d admins: got admins %v members %v, want %v %v", n, st.Admins, st.Members, want.Admins, want.Members)
		}
	}
}

// The same with an admin of the room voting to remove A: B's role also
// rests on A's entries from the fork on, so its vote does not pair with
// the fork evidence either, and the votes of the two branches do not
// combine. B's removal waits for a second admin; nobody loses a role.
//
// Requirements: T9, D6
func TestRemovalVotesRestingOnDifferentBranchesDoNotCombine(t *testing.T) {
	for _, n := range []int{2, 3} {
		r, honest, f := soleAdminFork(t, n)
		rx := r.next("X", kRemove, "A", f)
		rb := r.remove("B", "A", honest...)
		all := final.resolve(r.entries())
		wantReason(t, all, rx, ReasonForkBranch)
		wantReason(t, all, rb, ReasonForkBranch)
		st := agreeFromRoom(t, r, honest, f, rx, rb)
		wantReason(t, st, rb, ReasonNeedsSecond)
		before := final.resolve(r.entries(honest...))
		wantList(t, "admins", st.Admins, before.Admins...)
		wantList(t, "members", st.Members, before.Members...)
		wantStillRefused(t, r, honest, f, rx, rb)
	}
}

// Two admins whose roles rest on A's first branch remove A: on every
// machine holding the room A is removed, B and C stay admins and the
// members of that branch stay members. X never becomes an admin, and the
// fork stays open: those votes do not settle it.
//
// Requirements: T9, D6
func TestTwoAdminsOnOneBranchRemoveTheForkingKey(t *testing.T) {
	r, honest, f := soleAdminFork(t, 3)
	rx := r.next("X", kRemove, "A", f)
	rb := r.remove("B", "A", honest...)
	rc := r.remove("C", "A", honest...)
	st := agreeFromRoom(t, r, honest, f, rx, rb, rc)
	wantList(t, "admins", st.Admins, "B", "C")
	wantList(t, "members", st.Members, "B", "C", "P")
	wantApplied(t, st, rb)
	wantApplied(t, st, rc)
	wantStillRefused(t, r, honest, f, rx, rb, rc)
	if final.resolve(r.entries()).admins["X"] {
		t.Fatal("X is an admin in the whole set")
	}
}

// A branch with admins of its own: on A's second branch, A makes X an
// admin, then A and X make Y an admin, and X and Y vote to remove A. They
// are two admins, but both roles rest on that branch, and the room's
// admins rest on the other; neither pair settles the fork, machines
// holding the room keep its admins, and B and C can still remove A there.
//
// Requirements: T9, D6
func TestAForkedBranchWithAdminsOfItsOwnDoesNotSettleTheFork(t *testing.T) {
	r, honest, f := soleAdminFork(t, 3)
	fy := r.fork("A", 3, f, kAdmin, "Y", f)
	xy := r.next("X", kAdmin, "Y", f, fy)
	rx := r.next("X", kRemove, "A", f, fy, xy)
	ry := r.next("Y", kRemove, "A", f, fy, xy)
	branch := []string{f, fy, xy, rx, ry}
	if st := final.resolve(r.entries(append([]string{r.root}, branch...)...)); !st.admins["Y"] || st.admins["A"] {
		t.Fatalf("the branch alone should remove A: admins %v", st.Admins)
	}
	st := agreeFromRoom(t, r, honest, branch...)
	wantList(t, "admins", st.Admins, "A", "B", "C")
	rb := r.remove("B", "A", honest...)
	rc := r.remove("C", "A", honest...)
	st = agreeFromRoom(t, r, honest, append(branch, rb, rc)...)
	wantList(t, "admins", st.Admins, "B", "C")
	wantList(t, "members", st.Members, "B", "C", "P")
}

// The rule is narrow: when A forks after B and C were made admins, their
// roles do not rest on the fork, and one of them settles it with the
// evidence as before (rule 12).
//
// Requirements: T9, D6
func TestAForkAfterTheOtherAdminsWereNamedIsSettledByOneOfThem(t *testing.T) {
	r, honest := threeAdmins(t)
	lastA := r.last["A"]
	addD := r.add("A", "D", honest...)
	addE := r.fork("A", lastA.Seq+1, lastA.ID, kAdd, "E", honest...)
	rb := r.remove("B", "A", append(honest, addD)...)
	st := agreeFromRoom(t, r, honest, addD, addE, rb)
	wantApplied(t, st, rb)
	wantList(t, "admins", st.Admins, "B", "C")
	wantList(t, "members", st.Members, "B", "C", "D", "P")
}

// Found by the deep fork search: the rule binds only roles resting on
// grants the forking key signed alone. A and B made C an admin, A and C
// removed B, and B signs a second entry at its first position. C's role
// needed B's grant, but also A's, so C's vote with A's still removes B and
// C stays an admin.
//
// Requirements: T9, D6
func TestARoleThatAlsoNeededAnotherAdminsGrantIsNotBoundToTheFork(t *testing.T) {
	r := newRoom(t, "A")
	e1 := r.admin("A", "B")
	r.remove("A", "B", r.all()...)
	r.admin("A", "C", r.all()...)
	r.admin("B", "C", r.root, e1)
	rc := r.remove("C", "B", r.all()...)
	honest := r.all()
	f := r.put(entry{Author: "B", Seq: 1, Kind: kAdd, Target: "A", Parents: []string{r.root}})
	st := agreeFromRoom(t, r, honest, f)
	wantApplied(t, st, rc)
	wantList(t, "admins", st.Admins, "A", "C")
	wantList(t, "admins (whole set)", final.resolve(r.entries()).Admins, "A", "C")
}

// Found by the deep fork search: B and C removed A, then A's key signs a
// second entry at its position 2, where it had made B an admin as the only
// admin. Both votes rest on that grant, so the fork is never settled; every
// machine holding the room refuses it and keeps A removed.
//
// Requirements: T9, D6
func TestAForkSignedAfterTheKeysRemovalLeavesTheRemovalInPlace(t *testing.T) {
	r := newRoom(t, "A")
	e1 := r.admin("A", "B")
	r.admin("A", "C", r.all()...)
	r.remove("B", "A", r.root, e1)
	r.admin("B", "C", r.all()...)
	r.remove("C", "A", r.all()...)
	honest := r.all()
	f := r.fork("A", 2, r.root, kAdd, "A", r.root)
	rb := r.remove("B", "A", honest...)
	st := agreeFromRoom(t, r, honest, f, rb)
	wantList(t, "admins", st.Admins, "B", "C")
	wantList(t, "members", st.Members, "B", "C")
}
