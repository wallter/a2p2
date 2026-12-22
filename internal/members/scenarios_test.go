package members

import (
	"reflect"
	"testing"
)

func TestRemovedAdminsConcurrentRemovalOfCompromisedMachineStands(t *testing.T) {
	t.Parallel()
	r, h0 := threeAdmins(t)
	k := r.add("A", "K", h0...)
	h1 := r.all()

	ra := r.remove("A", "C", h1...)
	rb := r.remove("B", "C", h1...)

	rk := r.remove("C", "K", h1...)
	st := r.state(final)
	wantApplied(t, st, ra)
	wantApplied(t, st, rb)
	wantApplied(t, st, rk)
	wantApplied(t, st, k)
	wantList(t, "admins", st.Admins, "A", "B")
	wantList(t, "members", st.Members, "A", "B", "P")
}

func TestCreatorKeyIsRemovableByTwoOtherAdmins(t *testing.T) {
	t.Parallel()
	r, h0 := threeAdmins(t)
	r.remove("B", "A", h0...)
	r.remove("C", "A", h0...)
	h1 := r.all()
	st := r.state(final)
	wantList(t, "admins", st.Admins, "B", "C")
	wantList(t, "members", st.Members, "B", "C", "P")

	x := r.admin("A", "X", h0...)
	rmB := r.remove("A", "B", h0...)
	rmP := r.remove("A", "P", h0...)
	st = r.state(final)
	wantReason(t, st, x, ReasonAfterCut)
	wantReason(t, st, rmB, ReasonNeedsSecond)
	wantApplied(t, st, rmP)
	wantList(t, "admins", st.Admins, "B", "C")
	wantList(t, "members", st.Members, "B", "C")
	_ = h1
}

func TestNoRankAnyTwoAdminsRemoveTheThirdNoneAlone(t *testing.T) {
	t.Parallel()
	for _, target := range []string{"A", "B", "C"} {
		var others []string
		for _, k := range []string{"A", "B", "C"} {
			if k != target {
				others = append(others, k)
			}
		}
		r, h0 := threeAdmins(t)
		alone := r.remove(others[0], target, h0...)
		st := r.state(final)
		wantReason(t, st, alone, ReasonNeedsSecond)
		if !st.admins[target] {
			t.Fatalf("%s removed by one admin", target)
		}
		r.remove(others[1], target, h0...)
		st = r.state(final)
		if st.members[target] {
			t.Fatalf("%s not removed by two admins", target)
		}
	}
}

func TestCascadeFromVoidAdminVoidsItsGrantsKeepsItsRemovals(t *testing.T) {
	t.Parallel()
	r, _ := threeAdmins(t)
	r.admin("A", "D", r.all()...)
	r.admin("B", "D", r.all()...)
	r.add("A", "Q", r.all()...)
	h0 := r.all()
	wantList(t, "admins", r.state(final).Admins, "A", "B", "C", "D")

	r.remove("A", "C", h0...)
	r.remove("B", "C", h0...)

	gc := r.admin("C", "M", h0...)
	gd := r.admin("D", "M", h0...)
	h1 := append(append([]string(nil), h0...), gc, gd)
	rq := r.remove("M", "Q", h1...)
	an := r.add("M", "N", append(h1, rq)...)
	st := r.state(final)
	wantReason(t, st, gc, ReasonAfterCut)
	wantReason(t, st, gd, ReasonNeedsSecond)
	wantApplied(t, st, rq)
	wantReason(t, st, an, ReasonAuthorVoid)
	wantList(t, "admins", st.Admins, "A", "B", "D")
	wantList(t, "members", st.Members, "A", "B", "D", "P")
}

func TestIdleStolenKeyBackdatingCannotChangeAdminSet(t *testing.T) {
	t.Parallel()
	r, _ := threeAdmins(t)
	r.add("A", "D", r.all()...)
	old := r.all()
	r.admin("A", "D", r.all()...)
	r.admin("C", "D", r.all()...)
	wantList(t, "admins", r.state(final).Admins, "A", "B", "C", "D")
	rd := r.remove("B", "D", old...)
	ra := r.remove("B", "A", old...)
	x := r.admin("B", "X", old...)
	st := r.state(final)
	wantReason(t, st, rd, ReasonNeedsSecond)
	wantReason(t, st, ra, ReasonNeedsSecond)
	wantReason(t, st, x, ReasonNeedsSecond)
	wantList(t, "admins", st.Admins, "A", "B", "C", "D")
}

func TestRemovedAdminKeepsSigningGrantsVoidRemovalsCountOncePerTarget(t *testing.T) {
	t.Parallel()
	r, h0 := threeAdmins(t)
	r.remove("A", "C", h0...)
	r.remove("B", "C", h0...)
	gx := r.add("C", "X", h0...)
	rp := r.remove("C", "P", h0...)
	st := r.state(final)
	wantReason(t, st, gx, ReasonAfterCut)
	wantApplied(t, st, rp)
	wantList(t, "members", st.Members, "A", "B")

	back := r.add("A", "P", r.all()...)
	again := r.remove("C", "P", h0...)
	again2 := r.remove("C", "P", back)
	st = r.state(final)
	wantApplied(t, st, back)
	wantReason(t, st, again, ReasonNotMember)
	wantReason(t, st, again2, ReasonNotAdmin)
	wantList(t, "members", st.Members, "A", "B", "P")
}

func TestTwoAdminsAddSameMachineAtOnce(t *testing.T) {
	t.Parallel()
	r, h0 := threeAdmins(t)
	a := r.add("A", "D", h0...)
	b := r.add("B", "D", h0...)
	st := r.state(final)
	wantApplied(t, st, a)
	wantApplied(t, st, b)
	wantList(t, "members", st.Members, "A", "B", "C", "D", "P")

	r.remove("C", "D", a)
	wantList(t, "members", r.state(final).Members, "A", "B", "C", "P")
}

func TestConcurrentAddAndRemoveOfSameMachineRemovalWins(t *testing.T) {
	t.Parallel()
	r, h0 := threeAdmins(t)
	rm := r.remove("A", "P", h0...)
	add := r.add("B", "P", h0...)
	st := r.state(final)
	wantApplied(t, st, rm)
	wantReason(t, st, add, ReasonAlreadyMember)
	wantList(t, "members", st.Members, "A", "B", "C")

	r2, g0 := threeAdmins(t)
	addD := r2.add("B", "D", g0...)
	g1 := r2.all()
	rmD := r2.remove("A", "D", g1...)
	readd := r2.add("C", "D", addD)
	st = r2.state(final)
	wantApplied(t, st, rmD)
	wantReason(t, st, readd, ReasonAlreadyMember)
	if st.members["D"] {
		t.Fatal("removal should win")
	}
	knowing := r2.add("C", "D", r2.all()...)
	st = r2.state(final)
	wantApplied(t, st, knowing)
	if !st.members["D"] {
		t.Fatal("an add that saw the removal should re-admit")
	}
}

func TestMutualRemovalWithTwoThreeAndFourAdmins(t *testing.T) {
	t.Parallel()

	r := newRoom(t, "A")
	r.admin("A", "B")
	h := r.all()
	x, y := r.remove("A", "B", h...), r.remove("B", "A", h...)
	st := r.state(final)
	wantReason(t, st, x, ReasonNeedsSecond)
	wantReason(t, st, y, ReasonNeedsSecond)
	wantList(t, "admins", st.Admins, "A", "B")

	r3, h3 := threeAdmins(t)
	r3.remove("A", "B", h3...)
	r3.remove("B", "A", h3...)
	wantList(t, "admins", r3.state(final).Admins, "A", "B", "C")

	r3.remove("C", "B", h3...)
	wantList(t, "admins", r3.state(final).Admins, "A", "C")

	r4, _ := threeAdmins(t)
	r4.admin("A", "D", r4.all()...)
	r4.admin("B", "D", r4.all()...)
	h4 := r4.all()
	r4.remove("A", "C", h4...)
	r4.remove("B", "C", h4...)
	r4.remove("C", "A", h4...)
	r4.remove("D", "A", h4...)
	st = r4.state(final)
	wantList(t, "admins", st.Admins, "B", "D")
	wantList(t, "members", st.Members, "B", "D", "P")
}

func TestLostAdminOfThreeIsReplacedByTheOtherTwo(t *testing.T) {
	t.Parallel()
	r, h0 := threeAdmins(t)
	r.remove("A", "C", h0...)
	r.remove("B", "C", r.all()...)
	r.admin("A", "D", r.all()...)
	r.admin("B", "D", r.all()...)
	st := r.state(final)
	wantList(t, "admins", st.Admins, "A", "B", "D")
	wantList(t, "members", st.Members, "A", "B", "D", "P")
}

func TestLostAdminOfTwoLeavesMembersManageableAdminSetFixed(t *testing.T) {
	t.Parallel()
	r := newRoom(t, "A")
	r.admin("A", "B")
	a := r.add("A", "D", r.all()...)
	rm := r.remove("A", "D", r.all()...)
	x := r.remove("A", "B", r.all()...)
	y := r.admin("A", "E", r.all()...)
	st := r.state(final)
	wantApplied(t, st, a)
	wantApplied(t, st, rm)
	wantReason(t, st, x, ReasonNeedsSecond)
	wantReason(t, st, y, ReasonNeedsSecond)
	wantList(t, "admins", st.Admins, "A", "B")
}

func TestAllAdminsLostFreezesMembershipNobodyPromoted(t *testing.T) {
	t.Parallel()
	r, h0 := threeAdmins(t)
	ids := []string{
		r.add("P", "Z", h0...),
		r.admin("P", "P", h0...),
		r.remove("P", "A", h0...),
	}
	st := r.state(final)
	for _, id := range ids {
		wantReason(t, st, id, ReasonNotAdmin)
	}
	wantList(t, "admins", st.Admins, "A", "B", "C")
}

func TestOwnVoteOnOwnRemovalDoesNotCount(t *testing.T) {
	t.Parallel()
	r := newRoom(t, "A")
	r.admin("A", "D")
	r.admin("D", "C", r.all()...)
	pending := r.remove("D", "A", r.all()...)
	vote := r.admin("A", "C", r.all()...)
	self := r.remove("A", "A", r.all()...)
	st := r.state(final)
	wantReason(t, st, self, ReasonSelfVote)
	wantReason(t, st, pending, ReasonNeedsSecond)
	wantApplied(t, st, vote)
	wantList(t, "admins", st.Admins, "A", "C", "D")
}

func TestStolenKeyCompletingAPendingRemovalDecidesTheTargetsUnseenEntries(t *testing.T) {
	t.Parallel()
	build := func() (*room, []string) {
		r, _ := threeAdmins(t)
		r.admin("A", "D", r.all()...)
		r.admin("B", "D", r.all()...)
		h0 := r.all()
		pending := r.remove("D", "C", h0...)
		r.admin("C", "E", h0...)
		r.admin("A", "E", r.all()...)
		return r, append(h0, pending)
	}
	r, _ := build()
	wantList(t, "admins", r.state(final).Admins, "A", "B", "C", "D", "E")
	r.remove("B", "C", r.all()...)
	wantList(t, "honest completion", r.state(final).Admins, "A", "B", "D", "E")
	r2, seenByD := build()
	r2.remove("B", "C", seenByD...)
	wantList(t, "stolen completion", r2.state(final).Admins, "A", "B", "D")
}

func TestStolenKeyCanCompleteAPromotionBeatenByAConcurrentRemoval(t *testing.T) {
	t.Parallel()
	r, h0 := threeAdmins(t)
	rm := r.remove("B", "P", h0...)
	c := r.admin("C", "P", h0...)
	st := r.state(final)
	wantApplied(t, st, rm)
	wantReason(t, st, c, ReasonRemovalWins)
	wantList(t, "members", st.Members, "A", "B", "C")
	r.admin("A", "P", append(h0, c)...)
	st = r.state(final)
	wantReason(t, st, rm, ReasonNeedsSecond)
	wantList(t, "admins", st.Admins, "A", "B", "C", "P")
}

func TestSecondRemovalOfReadmittedAdminDoesNotReopenEarlierPeriod(t *testing.T) {
	t.Parallel()
	r := newRoom(t, "A")
	r.admin("A", "B")
	r.add("A", "D")
	r.admin("A", "C", r.all()...)
	r.admin("B", "C", r.all()...)
	h0 := r.all()
	r.remove("B", "A", h0...)
	r.remove("C", "A", h0...)
	h1 := r.all()
	r.add("B", "A", h1...)
	r.admin("B", "A", r.all()...)
	r.admin("C", "A", r.all()...)
	h2 := r.all()
	r.remove("B", "A", h2...)
	r.remove("C", "A", h2...)
	st := r.state(final)
	wantList(t, "admins", st.Admins, "B", "C")
	wantList(t, "members", st.Members, "B", "C", "D")
}

func TestLateVoteOnCompletedRemovalDoesNotUndoReadmission(t *testing.T) {
	t.Parallel()
	r, _ := threeAdmins(t)
	r.admin("A", "D", r.all()...)
	r.admin("B", "D", r.all()...)
	h0 := r.all()
	first := r.remove("A", "C", h0...)
	r.remove("B", "C", h0...)
	r.add("B", "C", r.all()...)
	r.admin("B", "C", r.all()...)
	r.admin("D", "C", r.all()...)
	wantList(t, "admins", r.state(final).Admins, "A", "B", "C", "D")
	r.remove("A", "C", append(h0, first)...)
	wantList(t, "admins", r.state(final).Admins, "A", "B", "C", "D")
}

func TestExtraRemovalVoteRevivesOnlyWhatItsSignerCouldGrantItself(t *testing.T) {
	t.Parallel()
	build := func() (*room, []string, string) {
		r, _ := threeAdmins(t)
		r.admin("A", "D", r.all()...)
		r.admin("B", "D", r.all()...)
		h0 := r.all()
		addE := r.add("C", "E", h0...)
		r.remove("A", "C", h0...)
		r.remove("B", "C", h0...)
		return r, h0, addE
	}
	r, _, addE := build()
	wantReason(t, r.state(final), addE, ReasonAfterCut)
	r.remove("D", "C", r.all()...)
	wantReason(t, r.state(final), addE, ReasonAfterCut)

	r2, h0, addE := build()
	r2.remove("D", "C", append(h0, addE)...)
	if !r2.state(final).members["E"] {
		t.Fatal("expected the concurrent vote to keep E")
	}
}

func TestExtraRemovalVoteCannotUndoACompletedPromotion(t *testing.T) {
	t.Parallel()
	r, _ := threeAdmins(t)
	r.add("A", "D", r.all()...)
	r.admin("A", "D", r.all()...)
	before := r.all()
	vc := r.admin("C", "D", r.all()...)
	rb := r.remove("B", "C", before...)
	r.remove("D", "C", append(before, vc, rb)...)
	wantList(t, "admins", r.state(final).Admins, "A", "B", "D")
	r.remove("A", "C", before...)
	wantList(t, "admins", r.state(final).Admins, "A", "B", "D")
}

func TestOneKeyCannotReviveAPromotionVoteAndSecondIt(t *testing.T) {
	t.Parallel()
	r, _ := threeAdmins(t)
	r.admin("A", "D", r.all()...)
	r.admin("B", "D", r.all()...)
	h0 := r.all()
	vc := r.admin("C", "E", h0...)
	r.remove("A", "C", h0...)
	r.remove("B", "C", h0...)
	r.remove("D", "C", append(h0, vc)...)
	vd := r.admin("D", "E", append(h0, vc)...)
	st := r.state(final)
	wantReason(t, st, vc, ReasonAfterCut)
	wantReason(t, st, vd, ReasonNeedsSecond)
	wantList(t, "admins", st.Admins, "A", "B", "D")
}

func TestStolenKeyCanSecondAVoidedPromotionVoteAndThenJoinTheRemoval(t *testing.T) {
	t.Parallel()
	r, _ := threeAdmins(t)
	r.admin("A", "D", r.all()...)
	r.admin("B", "D", r.all()...)
	h0 := r.all()
	vc := r.admin("C", "E", h0...)
	r.remove("A", "C", h0...)
	r.remove("B", "C", h0...)
	wantReason(t, r.state(final), vc, ReasonAfterCut)
	vd := r.admin("D", "E", append(h0, vc)...)
	r.remove("D", "C", append(h0, vc, vd)...)
	if !r.state(final).admins["E"] {
		t.Fatal("the limit no longer holds: update known gap 4 and atRest")
	}
	t.Skip("KNOWN GAP 4: one key can second a voided promotion vote and then revive it by joining the removal")
}

func TestExtraRemovalVoteCannotDropWhatARemoverSawTakeEffect(t *testing.T) {
	t.Parallel()
	r, _ := threeAdmins(t)
	r.admin("A", "D", r.all()...)
	r.admin("B", "D", r.all()...)
	h0 := r.all()
	addE := r.add("C", "E", h0...)
	r.remove("A", "C", append(h0, addE)...)
	r.remove("B", "C", h0...)
	r.remove("D", "C", h0...)
	if !r.state(final).members["E"] {
		t.Fatal("D's vote dropped an entry A had seen take effect")
	}
}

func TestSecondRemovalDoesNotReviveGrantVoidedByFirst(t *testing.T) {
	t.Parallel()
	r, h0 := threeAdmins(t)
	bad := r.add("A", "X", h0...)
	r.remove("B", "A", h0...)
	r.remove("C", "A", h0...)
	if r.state(final).members["X"] {
		t.Fatal("first removal should void A's addition of X")
	}
	r.add("B", "A", r.all()...)
	r.admin("B", "A", r.all()...)
	r.admin("C", "A", r.all()...)
	again := r.add("A", "Y", r.all()...)
	r.remove("B", "A", r.all()...)
	r.remove("C", "A", r.all()...)
	st := r.state(final)
	if st.members["X"] {
		t.Fatal("second removal revived a grant the first had voided")
	}
	wantApplied(t, st, again)
	wantReason(t, st, bad, ReasonAfterCut)
	wantList(t, "members", st.Members, "B", "C", "P", "Y")
}

func TestFirstThreeMachinesBecomeAdminsWithTwoAdminConfirmations(t *testing.T) {
	t.Parallel()
	r := newRoom(t, "A")
	b := r.admin("A", "B")
	c1 := r.admin("A", "C", r.all()...)
	st := r.state(final)
	wantApplied(t, st, b)
	wantReason(t, st, c1, ReasonNeedsSecond)
	c2 := r.admin("B", "C", r.all()...)
	st = r.state(final)
	wantApplied(t, st, c1)
	wantApplied(t, st, c2)
	wantList(t, "admins", st.Admins, "A", "B", "C")
}

func TestAdmittedCanShrinkWhenMoreEntriesArrive(t *testing.T) {
	t.Parallel()
	r := newRoom(t, "A")
	r.add("A", "B")
	before := r.state(final)
	wantList(t, "admitted", before.Admitted, "A", "B")
	r.put(entry{Author: "A", Seq: 2, Prev: r.root, Kind: kAdd, Target: "A", Parents: []string{r.root}})
	wantList(t, "admitted", r.state(final).Admitted, "A")

	r = newRoom(t, "A")
	h1 := []string{r.root, r.admin("A", "B")}
	r.add("A", "C", h1...)
	r.remove("A", "C", r.all()...)
	addC := r.add("B", "C", h1...)
	wantList(t, "admitted", r.state(final).Admitted, "A", "B", "C")
	r.remove("B", "C", append(h1, addC)...)
	wantList(t, "admitted", r.state(final).Admitted, "A", "B")
}

func (r *room) grant(author string, kind entryKind, target string, history bool, from map[string][]string, parents ...string) string {
	e := entry{Author: author, Kind: kind, Target: target, Seq: 1, History: history, From: from}
	if p, ok := r.last[author]; ok {
		e.Seq, e.Prev = p.Seq+1, p.ID
		parents = append(parents, p.ID)
	}
	e.Parents = uniq(parents)
	return r.put(e)
}

func TestPermissionComesFromCurrentGrantsAndTheMoreRestrictiveApplies(t *testing.T) {
	t.Parallel()
	r := newRoom(t, "A")
	h := []string{r.root, r.admin("A", "B")}
	gA := r.grant("A", kAdd, "C", true, nil, h...)
	gB := r.grant("B", kAdd, "C", false, map[string][]string{"A": {"a1"}, "B": {"b1"}}, h...)
	st := r.state(final)
	p := st.Permissions["C"]
	if p.All || p.Closed || !reflect.DeepEqual(p.From, map[string][]string{"A": {"a1"}, "B": {"b1"}}) || !reflect.DeepEqual(p.Grants, sortedKeys(map[string]bool{gA: true, gB: true})) {
		t.Fatalf("got %+v", p)
	}
	if !st.Permissions["A"].All {
		t.Fatalf("creator: %+v", st.Permissions["A"])
	}

	r.grant("A", kAdmin, "C", true, nil, r.all()...)
	r.grant("B", kAdmin, "C", true, nil, r.all()...)
	st = r.state(final)
	if !st.admins["C"] || !reflect.DeepEqual(st.Permissions["C"], p) {
		t.Fatalf("promotion changed the permission: %+v", st.Permissions["C"])
	}

	r.remove("A", "C", r.all()...)
	r.remove("B", "C", r.all()...)
	g3 := r.grant("A", kAdd, "C", true, nil, r.all()...)
	st = r.state(final)
	if p := st.Permissions["C"]; !p.All || !reflect.DeepEqual(p.Grants, []string{g3}) {
		t.Fatalf("after re-admission: %+v", p)
	}

	r2 := newRoom(t, "A")
	h = []string{r2.root, r2.admin("A", "B")}
	r2.grant("A", kAdd, "C", true, nil, h...)
	r2.grant("B", kAdd, "C", true, nil, h...)
	if p := r2.state(final).Permissions["C"]; !p.All {
		t.Fatalf("two grants with history: %+v", p)
	}
}

func TestGrantWithoutEffectContributesNoPermission(t *testing.T) {
	t.Parallel()
	r := newRoom(t, "A")
	r.add("A", "B")
	g := r.grant("A", kAdd, "C", true, nil, r.all()...)
	bad := r.grant("B", kAdd, "C", false, map[string][]string{"A": {"a1"}}, []string{r.root}...)
	st := r.state(final)
	wantReason(t, st, bad, ReasonNotAdmin)
	if p := st.Permissions["C"]; !p.All || !reflect.DeepEqual(p.Grants, []string{g}) {
		t.Fatalf("got %+v", p)
	}
}
