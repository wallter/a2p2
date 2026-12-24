package delivery

import (
	"errors"
	"testing"
)

func TestWithdrawDeletesAFileItsListAndAnyPartOrCopyOnEveryMachineThatLearnsOfIt(t *testing.T) {
	t.Parallel()
	w := room("A", "B", "C")
	m, h := sendFile(t, w, "A", "", "oops", "secret.env", "TOKEN=abc123")
	man := manifestHash(w, "A", m)
	for _, x := range []MachineID{"B", "C"} {
		pull(t, w, x, "A")
		shownTo(t, w, x)
	}
	must(fetch(w, "B", m, h, "A"))
	must(w.Fetch("C", "c", m, h, "A", FetchOpt{Max: 4}))
	must(w.Withdraw("A", "a", m))
	if w.HoldsAnyOf("A", h) || w.HoldsAnyOf("A", man) {
		t.Fatal("the author keeps the bytes or the list of its withdrawn message")
	}
	if !w.HoldsAnyOf("B", h) {
		t.Fatal("B dropped the bytes before it learned of the withdraw")
	}
	pull(t, w, "B", "A")
	pull(t, w, "C", "B")
	for _, x := range []MachineID{"B", "C"} {
		if w.HoldsAnyOf(x, h) || w.HoldsAnyOf(x, man) || len(w.Machine(x).st.files.disk) != 0 {
			t.Fatalf("%s keeps something of a withdrawn message: %v", x, w.Machine(x).st.files.disk)
		}
		if fi := wantState(t, w, x, m, h, FileGone); fi.Why != Withdrawn {
			t.Fatalf("%s: gone because %s", x, fi.Why)
		}
	}
}

func TestAWithdrawBetweenTwoPartsOfAFetchStopsTheRest(t *testing.T) {
	t.Parallel()
	w := room("A", "B", "C")
	m, h := sendFile(t, w, "A", "", "large", "x.bin", "0123456789abcdef")
	for _, x := range []MachineID{"B", "C"} {
		pull(t, w, x, "A")
		shownTo(t, w, x)
	}
	must(fetch(w, "B", m, h, "A"))
	must(w.Fetch("C", "c", m, h, "B", FetchOpt{Max: 6}))
	must(w.Withdraw("A", "a", m))
	pull(t, w, "B", "A")
	if _, err := fetch(w, "C", m, h, "B"); !errors.Is(err, ErrNotHeldFile) {
		t.Fatalf("the rest after B learned of the withdraw: %v", err)
	}
	pull(t, w, "C", "B")
	if w.HoldsAnyOf("C", h) {
		t.Fatal("C keeps the part after learning of the withdraw")
	}
}

func TestAReplacementListsOnlyTheFilesItsWriterListsAgain(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	m, h := sendFile(t, w, "A", "B", "v0", "a.txt", "aaa")
	pull(t, w, "B", "A")
	shownTo(t, w, "B")
	must(fetch(w, "B", m, h, "A"))

	n := must(w.ReplaceWithFiles("A", "a", m, "v1, same file", "sha384:"+h))
	must(w.Decide("A", n, true))
	pull(t, w, "B", "A")
	es := shownTo(t, w, "B")
	if len(es) != 1 || es[0].Kind != ReplacedNotice || len(es[0].Files) != 1 || es[0].Files[0].Hash != h {
		t.Fatalf("replaced notice %+v", es)
	}
	wantState(t, w, "B", m, h, FileHere)

	must(w.Replace("A", "a", m, "v2, no files"))
	pull(t, w, "B", "A")
	if fi := wantState(t, w, "B", m, h, FileGone); fi.Why != Live {
		t.Fatalf("why %s, want the replacement dropped it", fi.Why)
	}
	if w.HoldsAnyOf("B", h) || w.HoldsAnyOf("A", h) {
		t.Fatal("bytes of a file no version lists are kept")
	}
	if _, err := w.ReplaceWithFiles("A", "a", m, "v3", "sha384:"+h); !errors.Is(err, ErrNotHeld) {
		t.Fatalf("a dropped file cannot be listed again by hash: %v", err)
	}
}

func TestAnAgentMayNotFetchAFileOfAReplacementItWasNotShown(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	m, _ := sendFile(t, w, "A", "B", "v0", "a.txt", "aaa")
	pull(t, w, "B", "A")
	shownTo(t, w, "B")
	w.PutLocalFile("A", "b.txt", "bbb")
	n := must(w.ReplaceWithFiles("A", "a", m, "v1", "b.txt"))
	must(w.Decide("A", n, true))
	pull(t, w, "B", "A")
	if _, err := fetch(w, "B", m, hashBody("bbb"), "A"); !errors.Is(err, ErrNotAllow) {
		t.Fatalf("fetch of a version never shown: %v", err)
	}
	shownTo(t, w, "B")
	must(fetch(w, "B", m, hashBody("bbb"), "A"))
}

func TestAFileExpiresWithItsTextByEachHoldersClock(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	m, h := sendFile(t, w, "A", "B", "monthly", "m.csv", "1,2,3")
	pull(t, w, "B", "A")
	shownTo(t, w, "B")
	must(fetch(w, "B", m, h, "A"))
	w.SetSkew("B", 2*Day)
	w.Advance(28*Day + Hour)
	if w.HoldsAnyOf("B", h) || w.HoldsAnyOf("B", manifestHash(w, "B", m)) {
		t.Fatal("B's clock is past 30 days and the bytes or the list are still there")
	}
	if fi := wantState(t, w, "B", m, h, FileGone); fi.Why != Expired {
		t.Fatalf("why %s", fi.Why)
	}
	if !w.HoldsAnyOf("A", h) {
		t.Fatal("A's clock is not past 30 days")
	}
	w.SetSkew("B", 0)
	if _, err := fetch(w, "B", m, h, "A"); !errors.Is(err, ErrFileGone) && !errors.Is(err, ErrNotAllow) {
		t.Fatalf("fetch after expiry with the clock set back: %v", err)
	}
	w.Advance(2 * Day)
	if w.HoldsAnyOf("A", h) {
		t.Fatal("the author keeps bytes past 30 days")
	}
}

func TestANewcomerWithoutHistoryGetsNeitherTheListNorTheBytesOfAnEarlierFile(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	m, h := sendFile(t, w, "A", "", "before D", "old.txt", "old")
	pull(t, w, "B", "A")
	must(w.Admit("D", "B", false, "d"))
	pull(t, w, "D", "B")
	pull(t, w, "D", "A")
	man := manifestHash(w, "D", m)
	if _, known := w.ManifestOf("D", m); known || w.HoldsAnyOf("D", man) {
		t.Fatal("D holds the list of a message it may not read")
	}
	if fi := wantState(t, w, "D", m, h, FileGone); fi.Why != NotAdmitted {
		t.Fatalf("why %s", fi.Why)
	}
	for _, s := range []MachineID{"A", "B"} {
		for _, x := range []string{man, h} {
			if _, ok := w.Machine(s).mayServe("D", m, x, w.Now); ok {
				t.Fatalf("%s would serve %s to a no-history newcomer", s, x[:8])
			}
		}
	}
	m2, h2 := sendFile(t, w, "A", "", "after D", "new.txt", "new")
	pull(t, w, "D", "A")
	shownTo(t, w, "D")
	if r := must(fetch(w, "D", m2, h2, "A")); !r.Complete {
		t.Fatalf("%+v", r)
	}
}

func TestANewReferenceToAKnownHashDoesNotWidenWhoIsServed(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	m1, h := sendFile(t, w, "A", "", "before D", "payroll.csv", "alice,100")
	pull(t, w, "B", "A")
	shownTo(t, w, "B")
	must(fetch(w, "B", m1, h, "A"))
	must(w.Admit("D", "B", false, "d"))
	pull(t, w, "D", "B")

	man := encodeManifest("d-salt", []FileRef{{Name: "x", Size: len("alice,100"), Hash: h}})
	m2 := must(w.send("D", "d", Msg{Body: "mine"}, hashBody(man)))
	w.anyFiles = true
	w.Machine("D").commitBlob(hashBody(man), man, m2)
	for _, s := range []MachineID{"A", "B"} {
		pull(t, w, s, "D")
	}
	if _, err := w.fetch(w.Machine("D"), m2, h, "B", FetchOpt{}); !errors.Is(err, ErrNotHeldFile) && !errors.Is(err, ErrNotYet) {
		t.Fatalf("B served a known hash for D's new message: %v", err)
	}
	if w.HoldsAnyOf("D", h) {
		t.Fatal("D got the bytes")
	}
	shownTo(t, w, "B")
	if r := must(fetch(w, "B", m2, h, "D")); !r.Local {
		t.Fatalf("B should use the bytes it holds: %+v", r)
	}
	if _, ok := w.Machine("B").mayServe("D", m2, h, w.Now); ok {
		t.Fatal("B would serve D's copied reference")
	}
}

func TestARemovedMachineIsNotServedAFile(t *testing.T) {
	t.Parallel()
	w := room("A", "B", "C")
	m, h := sendFile(t, w, "A", "", "all", "f.txt", "data")
	pull(t, w, "C", "A")
	shownTo(t, w, "C")
	if err := w.Remove("C", "A"); err != nil {
		t.Fatal(err)
	}
	if _, err := fetch(w, "C", m, h, "A"); !errors.Is(err, ErrNotHeldFile) {
		t.Fatalf("a removed machine was served: %v", err)
	}
	pull(t, w, "B", "A")
	shownTo(t, w, "B")
	must(fetch(w, "B", m, h, "A"))
	if r := must(fetch(w, "C", m, h, "B")); !r.Complete {
		t.Fatalf("stale member: %+v", r)
	}
	must(w.Learn("B"))
	if _, ok := w.Machine("B").mayServe("C", m, h, w.Now); ok {
		t.Fatal("B serves C after learning of the removal")
	}
}

func TestAFetchOverTheRoomsBudgetIsRefusedBeforeAnythingMoves(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	m1, h1 := sendFile(t, w, "A", "B", "one", "1.bin", "123456")
	m2, h2 := sendFile(t, w, "A", "B", "two", "2.bin", "abcdef")
	pull(t, w, "B", "A")
	shownTo(t, w, "B")
	w.SetFileBudget("B", w.Machine("B").st.files.used()+16)
	must(fetch(w, "B", m1, h1, "A"))
	before := len(w.Transfers())
	if r, err := fetch(w, "B", m2, h2, "A"); !errors.Is(err, ErrNoSpace) || r.Got != 0 || len(w.Transfers()) != before {
		t.Fatalf("over budget: %+v %v", r, err)
	}
	must(w.Withdraw("A", "a", m1))
	pull(t, w, "B", "A")
	if r := must(fetch(w, "B", m2, h2, "A")); !r.Complete {
		t.Fatalf("after the first went: %+v", r)
	}
}
