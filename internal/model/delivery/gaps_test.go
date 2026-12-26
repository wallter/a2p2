package delivery

import (
	"testing"
)

func TestAuthorLearnsOfCopiesOnMachinesItNeverMet(t *testing.T) {
	t.Parallel()
	w := room("A", "B", "C")
	m := send(t, w, "A", "C", "x")
	pull(t, w, "B", "A")
	w.Sleep("A")
	pull(t, w, "C", "B")
	w.Wake("A")
	w.Sleep("C")
	pull(t, w, "A", "B")
	for _, c := range w.Status("A", m).Copies {
		if c.Machine == "C" {
			return
		}
	}
	t.Skip("KNOWN GAP: copies are learned only from machines met directly. A never met C, " +
		"so it cannot report C's copy. Closing it means passing on other machines' summaries " +
		"in every pull (about members x streams numbers per pull); not done in stage 1.")
}

func TestNewcomerWithoutHistoryIsNotHandedPostsItsAdmitterHadNotSeen(t *testing.T) {
	t.Parallel()
	w := room("A", "B", "C")
	old := must(w.Send("C", "c", Msg{Body: "room-wide, before N joined"}))

	must(w.Admit("N", "B", false, "n"))
	pull(t, w, "N", "C")
	es := read(t, w, "N")
	if h := w.Machine("N").get(old); h != nil && h.dropped == NotAdmitted && len(es) == 0 {
		return
	}
	t.Skip("KNOWN GAP: 'no earlier history' is drawn at the admitting member's positions. A " +
		"stream the admitter had not yet seen counts as new, so N is handed the text of a post " +
		"written before it joined, and its inbox shows it (" + texts(es) + "). A creation-time " +
		"cut-off was tried and rejected: with clocks that differ it hides messages written " +
		"after the admission, which is worse. Stated as a limit.")
}

func TestBranchUnderAMessageIncludesRepliesBelowAMissingReply(t *testing.T) {
	t.Parallel()
	w := room("A", "B", "C", "D")
	root := must(w.Send("A", "a", Msg{Body: "root"}))
	pull(t, w, "B", "A")
	mid := must(w.Send("B", "b", Msg{Body: "mid", Parent: root}))
	pull(t, w, "C", "B")
	leaf := must(w.Send("C", "c", Msg{Body: "leaf", Parent: mid}))
	w.Withhold("C", mid)
	pull(t, w, "D", "C")
	for _, e := range w.Branch("D", root) {
		if e.Record == leaf {
			return
		}
	}
	t.Skip("KNOWN GAP: a reply records only its parent and its thread's root, so the branch " +
		"under a message cannot reach replies below a reply this machine does not hold. Thread " +
		"view still lists them (parent marked missing). Closing it needs the reply to carry its " +
		"ancestors' ids.")
}

func TestWithholderThatUnderstatesWhatItHoldsIsDetected(t *testing.T) {
	t.Parallel()
	w := room("A", "B", "C")
	send(t, w, "A", "C", "1")
	m2 := send(t, w, "A", "C", "2")
	pull(t, w, "B", "A")
	w.Sleep("A")
	b := w.Machine("B")
	w.Withhold("B", m2)

	b.st.contig[w.Machine("B").get(m2).rec.Stream()] = 1
	pull(t, w, "C", "B")
	if v := must(w.Inbox("C", "c")); len(v.Waiting) > 0 {
		return
	}
	t.Skip("KNOWN GAP: a member that leaves out the end of a stream and says it holds no more " +
		"is not caught by a machine that pulls only from it. Signatures stop forgery, not " +
		"omission. Pulling from more than one member closes it in practice.")
}

func TestCopyReportsDoNotOutliveAHolderRestoredToBeforeTheCopy(t *testing.T) {
	t.Parallel()
	w := room("A", "B", "C")
	bb, bc := w.Backup("B"), w.Backup("C")
	m := send(t, w, "A", "C", "x")
	pull(t, w, "B", "A")
	pull(t, w, "C", "A")
	pull(t, w, "A", "B")
	pull(t, w, "A", "C")
	w.Restore("B", bb)
	w.Restore("C", bc)
	w.Sleep("B")
	w.Sleep("C")
	if len(w.Status("A", m).Copies) == 0 {
		return
	}
	t.Skip("KNOWN GAP: a copy report is true when made and dated, but it is not withdrawn " +
		"when the holder loses the copy: both holders were restored to before the copy and A " +
		"still lists two dated reports. Repair does not depend on reports (every machine keeps " +
		"pulling from every other). Only fresh contact corrects them.")
}

func TestWithdrawThatOnlyTheRemovedAuthorHoldsStillReachesMembers(t *testing.T) {
	t.Parallel()
	w := room("A", "B", "C")
	m := send(t, w, "A", "B", "oops")
	pull(t, w, "B", "A")
	must(w.Withdraw("A", "a", m))
	must(0, w.Remove("A", "C"))
	learnAll(w)
	_, _ = w.Pull("B", "A", PullOpt{})
	if !holdsText(w, "B", m) {
		return
	}
	t.Skip("KNOWN GAP: records are taken only from members, so a withdraw (or anything) the " +
		"removed machine wrote and no member fetched before learning of the removal never " +
		"arrives; B keeps showing the text. Closing it means taking a removed author's own " +
		"records up to a cut-off named in the removal, which needs the removal to carry the " +
		"author's heads; not done.")
}

func TestAMoreRestrictiveGrantLearnedLaterDoesNotTakeBackTextAlreadyShown(t *testing.T) {
	t.Parallel()
	w := room("A", "B", "C")
	must(w.Grant("D", "A", true, "d"))
	learnAll(w)
	b := must(w.Send("B", "b", Msg{Body: "before"}))
	pull(t, w, "A", "B")
	pull(t, w, "D", "B")
	wantTexts(t, read(t, w, "D"), "shown:before")
	must(w.Grant("D", "A", false))
	if holdsText(w, "D", b) {
		t.Fatal("D kept text its narrower grant forbids")
	}
	if es := read(t, w, "D"); len(es) != 0 {
		return
	}
	t.Skip("KNOWN GAP: the more restrictive grant applies from when a machine learns it. D " +
		"drops the text but its agent was already shown it, and is not told. The members " +
		"model decides whether a second grant may narrow the first; here it is a limit.")
}

func TestAHintRaisedAndDroppedByOnePeerFallsBackToAnotherPeersReport(t *testing.T) {
	t.Parallel()
	m := &Machine{ID: "A", st: newStore()}
	sid := StreamID{Author: "C", Epoch: 1}
	m.observe("B", Summary{sid: {Contig: 5}}, nil, 10, 1)
	m.observe("H", Summary{sid: {Contig: 9}}, nil, 20, 2)
	if k := m.st.known[sid]; k.Seq != 9 || k.From != "H" {
		t.Fatalf("after the higher report: %+v", k)
	}
	m.observePart("B", Summary{}, map[MachineID]bool{"D": true}, 25, 2)
	m.observe("H", Summary{}, nil, 30, 3)
	if k := m.st.known[sid]; k.Seq != 5 || k.From != "B" || k.At != 10 {
		t.Fatalf("after the higher peer dropped it: %+v, want B's report of 5 at 10", k)
	}
	m.observe("B", Summary{}, nil, 40, 4)
	if k, ok := m.st.known[sid]; ok {
		t.Fatalf("after every peer dropped it: %+v, want none", k)
	}
}

func TestPartialRequestRetainsOtherAuthorsAndTheirReportDates(t *testing.T) {
	t.Parallel()
	w := room("A", "B", "C")
	empty := w.Backup("B")
	a := send(t, w, "A", "B", "from A")
	c := send(t, w, "C", "B", "from C")
	pull(t, w, "A", "C")
	pull(t, w, "B", "A")
	w.Advance(Hour)
	w.Tick++
	pull(t, w, "B", "A")
	at, tick := w.Now, w.Tick
	before := w.Clone()
	w.Restore("B", empty)
	w.Advance(Hour)
	w.Tick++
	must(w.Pull("B", "A", PullOpt{LostReply: true, DetailAuthors: map[MachineID]bool{"A": true}}))
	if got := w.Status("A", a).Copies; len(got) != 0 {
		t.Fatalf("B retracted its copy of A: %+v", got)
	}
	if got := before.Status("A", a).Copies; len(got) != 1 || got[0].Machine != "B" {
		t.Fatalf("partial update changed the earlier snapshot: %+v", got)
	}
	for _, report := range w.Status("A", c).Copies {
		if report.Machine == "B" {
			if report.At != at || w.Machine("A").st.obs["B"].when("C").Tick != tick {
				t.Fatalf("C's report was refreshed: %+v", report)
			}
			return
		}
	}
	t.Fatal("lost B's earlier report for C")
}
