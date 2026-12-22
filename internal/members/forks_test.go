package members

import (
	"math/rand"
	"reflect"
	"testing"
)

func (r *room) fork(author string, seq int64, prev string, kind entryKind, target string, parents ...string) string {
	e := newEntry(entry{Author: author, Seq: seq, Prev: prev, Kind: kind, Target: target, Parents: uniq(append(parents, prev))})
	r.byID[e.ID] = e
	return e.ID
}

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

func TestStolenCreatorKeyForkFromFirstEntryIsRefusedByEveryMember(t *testing.T) {
	t.Parallel()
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

	addD := r.add("B", "D", h0...)
	machines[0].receive(r.byID[addD])
	d := machineWith(machines[0].offer())
	if st := d.State(); !st.members["D"] || st.admins["X"] {
		t.Fatalf("new member fooled: admins %v members %v", st.Admins, st.Members)
	}

	lone := machineWith([]entry{r.byID[r.root]})
	lone.receive(forged...)
	if !lone.State().admins["X"] {
		t.Fatal("expected a machine with only the create entry to take the fork")
	}
}

func TestForkInsideSoleAdminPeriodFoolsOnlyMachinesMissingThatEntry(t *testing.T) {
	t.Parallel()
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

func TestBackupRestoreForkIsSettledByRemovalOfTheForkingAdmin(t *testing.T) {
	t.Parallel()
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

func TestForkInTwoAdminRoomIsSettledByTheOtherAdminAlone(t *testing.T) {
	t.Parallel()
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

func twoAdminFork(t *testing.T) (r *room, h1 []string, addD, addE string) {
	r = newRoom(t, "A")
	r.admin("A", "B")
	lastB := r.next("B", kAdd, "P", r.all()...)
	h1 = r.all()
	addD = r.add("B", "D", h1...)
	addE = r.fork("B", 2, lastB, kAdd, "E", h1...)
	return r, h1, addD, addE
}

func TestForkSettledByOneRemoverKeepsTheBranchItHadSeen(t *testing.T) {
	t.Parallel()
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

func TestForkEvidenceNeedsTwoEntriesByOneKeyAtOnePosition(t *testing.T) {
	t.Parallel()
	r := newRoom(t, "A")
	r.admin("A", "B")
	addP := r.add("B", "P", r.all()...)
	addQ := r.add("A", "Q", r.all()...)
	r.add("B", "D", r.all()...)
	ra := r.remove("A", "B", r.all()...)
	es := r.entries(r.all()...)
	es = append(es, r.byID[addP], r.byID[addQ], r.byID[ra])
	st := final.resolve(es)
	wantReason(t, st, ra, ReasonNeedsSecond)
	wantList(t, "admins", st.Admins, "A", "B")
}

func TestForkByMemberWhoIsNotAnAdminChangesNothing(t *testing.T) {
	t.Parallel()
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

func TestAFirstEntryThatHadNotSeenTheGrantNamingItsKeyIsInvalid(t *testing.T) {
	t.Parallel()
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

func TestAFirstEntryThatSawTheGrantThroughAnAncestorIsAccepted(t *testing.T) {
	t.Parallel()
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

func TestEntriesOfAKeyNeverMadeAnAdminAreInvalid(t *testing.T) {
	t.Parallel()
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

func TestReadmittedAdminAfterSettledForkCanGrantAgain(t *testing.T) {
	t.Parallel()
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

func TestForkTurningAnEarlierRemovalIntoAnAdminRemovalKeepsLaterGrants(t *testing.T) {
	t.Parallel()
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

func TestStolenKeyCanSecondAForkingKeysVoidedRemovalAndThenJoinTheRemoval(t *testing.T) {
	t.Parallel()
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

func TestOneOpenForkDoesNotHoldBackSettlingAnother(t *testing.T) {
	t.Parallel()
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

func TestSettlingRemovalNamesOnlyAcceptedEntries(t *testing.T) {
	t.Parallel()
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

func TestSettlingRemovalThatNamesAnotherOpenForkWaitsForIt(t *testing.T) {
	t.Parallel()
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

func TestAVoteWhoseRoleRestsOnAForkedBranchDoesNotPairWithTheEvidence(t *testing.T) {
	t.Parallel()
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

func TestRemovalVotesRestingOnDifferentBranchesDoNotCombine(t *testing.T) {
	t.Parallel()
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

func TestTwoAdminsOnOneBranchRemoveTheForkingKey(t *testing.T) {
	t.Parallel()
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

func TestAForkedBranchWithAdminsOfItsOwnDoesNotSettleTheFork(t *testing.T) {
	t.Parallel()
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

func TestAForkAfterTheOtherAdminsWereNamedIsSettledByOneOfThem(t *testing.T) {
	t.Parallel()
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

func TestARoleThatAlsoNeededAnotherAdminsGrantIsNotBoundToTheFork(t *testing.T) {
	t.Parallel()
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

func TestAForkSignedAfterTheKeysRemovalLeavesTheRemovalInPlace(t *testing.T) {
	t.Parallel()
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
