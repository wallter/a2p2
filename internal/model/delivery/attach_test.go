package delivery

import (
	"errors"
	"testing"
)

func sendFile(t *testing.T, w *World, from, to MachineID, text, path, data string) (RecordID, string) {
	t.Helper()
	w.PutLocalFile(from, path, data)
	msg := Msg{Body: text}
	if to != "" {
		msg.To = []Addr{at(to)}
	}
	n := must(w.SendFiles(from, ag(from), msg, path))
	return must(w.Decide(from, n, true)), hashBody(data)
}

func shownTo(t *testing.T, w *World, m MachineID) []Entry {
	t.Helper()
	return read(t, w, m)
}

func showThread(t *testing.T, w *World, m MachineID, msg RecordID) {
	t.Helper()
	if err := w.Showed(m, ag(m), w.Thread(m, msg)); err != nil {
		t.Fatal(err)
	}
}

func fetch(w *World, m MachineID, msg RecordID, hash string, from MachineID) (FetchResult, error) {
	return w.Fetch(m, ag(m), msg, hash, from, FetchOpt{})
}

func wantState(t *testing.T, w *World, m MachineID, msg RecordID, hash string, want FileState) FileInfo {
	t.Helper()
	fi := w.FileStatus(m, msg, hash)
	if fi.State != want {
		t.Fatalf("%s: file is %s (why %s, holders %+v), want %s", m, fi.State, fi.Why, fi.Holders, want)
	}
	return fi
}

func manifestHash(w *World, m MachineID, msg RecordID) string {
	return w.Machine(m).get(msg).rec.Manifest
}

func outboundOnly(w *World, ids ...MachineID) {
	for _, id := range ids {
		w.Machine(id).NoInbound = true
	}
}

func TestAFileIsSentOnlyAfterAPersonApprovesTheBytesStagedWhenTheAgentAsked(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	w.PutLocalFile("A", "report.txt", "draft one")
	n := must(w.SendFiles("A", "a", Msg{Body: "see attached", To: []Addr{at("B")}}, "report.txt"))
	if !w.Waiting(n) || !w.Staged("A") {
		t.Fatal("the request does not wait for a person with its bytes staged")
	}
	if r := pull(t, w, "B", "A"); r.Stored != 0 {
		t.Fatalf("something was written before the person decided: %+v", r)
	}

	w.PutLocalFile("A", "report.txt", "draft two, with secrets")
	m := must(w.Decide("A", n, true))
	if w.Staged("A") {
		t.Fatal("staging outlives the approval")
	}
	if _, err := w.Decide("A", n, true); !errors.Is(err, ErrNoProposal) {
		t.Fatalf("a second decision: %v", err)
	}
	pull(t, w, "B", "A")
	es := shownTo(t, w, "B")
	if len(es) != 1 || len(es[0].Files) != 1 || es[0].Files[0].Hash != hashBody("draft one") || es[0].Files[0].Size != 9 {
		t.Fatalf("B was shown %+v", es)
	}
	must(fetch(w, "B", m, hashBody("draft one"), "A"))
	if b, _ := w.FileBytes("B", hashBody("draft one")); b != "draft one" {
		t.Fatalf("B got %q", b)
	}

	n2 := must(w.SendFiles("A", "a", Msg{Body: "and this"}, "report.txt"))
	if !w.Staged("A") {
		t.Fatal("not staged")
	}
	if _, err := w.Decide("A", n2, false); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Decide("A", n2, true); !errors.Is(err, ErrNoProposal) {
		t.Fatalf("approving a declined request: %v", err)
	}
	if r := pull(t, w, "B", "A"); r.Stored != 0 {
		t.Fatalf("a declined message was written: %+v", r)
	}
	if w.Staged("A") || w.HoldsAnyOf("A", hashBody("draft two, with secrets")) {
		t.Fatal("the declined file's staged copy is kept")
	}
}

func TestAStagedSendExpiresAfterADayAndASelfVoidDropsIt(t *testing.T) {
	t.Parallel()
	w := room("A", "B", "C")
	w.PutLocalFile("C", "x", "xxx")
	n := must(w.SendFiles("C", "c", Msg{Body: "x"}, "x"))
	w.Advance(Day)
	if w.Staged("C") || w.Waiting(n) {
		t.Fatal("a request a day old still waits")
	}
	if _, err := w.Decide("C", n, true); !errors.Is(err, ErrNoProposal) {
		t.Fatalf("approving an expired request: %v", err)
	}
	n2 := must(w.SendFiles("C", "c", Msg{Body: "x"}, "x"))
	if err := w.VoidAdmission("C", "A"); err != nil {
		t.Fatal(err)
	}
	for w.machines["C"].st.view.out["C"] != Void {
		must(w.Learn("C"))
	}
	if w.Staged("C") {
		t.Fatal("a voided machine keeps its staged send")
	}
	if _, err := w.Decide("C", n2, true); !errors.Is(err, ErrNoProposal) {
		t.Fatalf("approving after a self-void: %v", err)
	}
}

func TestAReaderGetsTheListAtOnceAndTheBytesOnlyWhenItsAgentAsks(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	m, h := sendFile(t, w, "A", "B", "logs", "build.log", "line 1\nline 2\n")
	pull(t, w, "B", "A")
	if _, known := w.ManifestOf("B", m); !known {
		t.Fatal("the manifest, the cheap first step, did not come with the pull")
	}
	if w.HoldsAnyOf("B", h) {
		t.Fatal("file bytes came without being asked for")
	}
	wantState(t, w, "B", m, h, FileNotAsked)
	if _, err := fetch(w, "B", m, h, "A"); !errors.Is(err, ErrNotAllow) {
		t.Fatalf("fetch before the agent was shown the message: %v", err)
	}
	es := shownTo(t, w, "B")
	if len(es) != 1 || len(es[0].Files) != 1 || es[0].Files[0].Name != "build.log" || es[0].FilesPending {
		t.Fatalf("entry %+v", es)
	}
	r := must(fetch(w, "B", m, h, "A"))
	if !r.Complete || r.Got != 14 {
		t.Fatalf("fetch %+v", r)
	}
	fi := wantState(t, w, "B", m, h, FileHere)
	if len(fi.Holders) != 1 || fi.Holders[0].Machine != "A" || fi.Holders[0].Answer != AnsHas {
		t.Fatalf("holders %+v", fi.Holders)
	}
	if !w.CopyFor("B", "b", m, h) {
		t.Fatal("no copy was written for the agent")
	}
}

func TestAReaderIsToldAMessageHasFilesBeforeTheirListArrives(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	outboundOnly(w, "A", "B")
	m, h := sendFile(t, w, "A", "B", "see list", "l.txt", "l")
	w.Machine("A").NoInbound = false
	pull(t, w, "B", "A")
	w.Machine("A").NoInbound = true

	delete(w.Machine("B").st.files.held, manifestHash(w, "B", m))
	es := shownTo(t, w, "B")
	if len(es) != 1 || !es[0].FilesPending || es[0].Files != nil || es[0].Text != "see list" {
		t.Fatalf("entry %+v", es)
	}
	wantState(t, w, "B", m, h, FileListPending)
}

func TestAMemberServingWrongBytesIsRefusedAndAnHonestHolderStillServes(t *testing.T) {
	t.Parallel()
	w := room("A", "B", "C")
	m, h := sendFile(t, w, "A", "", "all of you", "a.bin", "0123456789")
	for _, x := range []MachineID{"B", "C"} {
		pull(t, w, x, "A")
		shownTo(t, w, x)
	}
	must(fetch(w, "B", m, h, "A"))
	w.TamperFiles(func(s MachineID, _, data string) string {
		if s == "B" {
			return "0123456780"
		}
		return data
	})
	if _, err := fetch(w, "C", m, h, "B"); !errors.Is(err, ErrBadFile) || w.HoldsAnyOf("C", h) {
		t.Fatalf("wrong bytes: %v", err)
	}
	before := len(w.Transfers())
	w.TamperFiles(func(s MachineID, _, data string) string {
		if s == "B" {
			return data + "and more, never ending"
		}
		return data
	})
	if _, err := fetch(w, "C", m, h, "B"); !errors.Is(err, ErrBadFile) || w.HoldsAnyOf("C", h) {
		t.Fatalf("more bytes than declared: %v", err)
	}
	if len(w.Transfers()) != before {
		t.Fatal("a wrong declared total was received before it was refused")
	}
	w.TamperFiles(nil)
	if r := must(fetch(w, "C", m, h, "A")); !r.Complete {
		t.Fatalf("honest holder: %+v", r)
	}
}

func TestAResumedFetchContinuesFromAnotherHolderAndChecksTheWhole(t *testing.T) {
	t.Parallel()
	w := room("A", "B", "C")
	m, h := sendFile(t, w, "A", "", "big one", "big.bin", "abcdefghijklmnop")
	for _, x := range []MachineID{"B", "C"} {
		pull(t, w, x, "A")
		shownTo(t, w, x)
	}
	must(fetch(w, "B", m, h, "A"))
	if r := must(w.Fetch("C", "c", m, h, "A", FetchOpt{Max: 5})); r.Complete || r.Got != 5 {
		t.Fatalf("first part %+v", r)
	}
	wantState(t, w, "C", m, h, FilePartial)
	if _, ok := w.FileBytes("C", h); ok || w.CopyFor("C", "c", m, h) {
		t.Fatal("a partial download is exposed")
	}
	w.Sleep("A")
	if r := must(fetch(w, "C", m, h, "B")); !r.Complete || r.Got != 11 {
		t.Fatalf("rest from B %+v", r)
	}
	if b, _ := w.FileBytes("C", h); b != "abcdefghijklmnop" {
		t.Fatalf("bytes %q", b)
	}
}

func TestAFileWhoseOnlyHolderIsGoneIsUnavailableAndTheReaderIsToldSo(t *testing.T) {
	t.Parallel()
	w := room("A", "B", "C")
	w.SetFileMode("C", FilesOff)
	m, h := sendFile(t, w, "A", "", "the plan", "plan.md", "# plan")
	pull(t, w, "B", "A")
	pull(t, w, "C", "A")
	shownTo(t, w, "B")
	nid := w.DiskLost("A")
	w.SetFileMode(nid, FilesOff)
	pull(t, w, nid, "B")
	for _, s := range []MachineID{nid, "C"} {
		if _, err := fetch(w, "B", m, h, s); !errors.Is(err, ErrNotHeldFile) {
			t.Fatalf("fetch from %s: %v", s, err)
		}
	}
	fi := wantState(t, w, "B", m, h, FileUnavailable)
	if len(fi.Holders) != 2 || fi.Holders[0].Answer != AnsNo || fi.Holders[1].Answer != AnsNo {
		t.Fatalf("holders %+v", fi.Holders)
	}
	if es := w.Thread("B", m); len(es) != 1 || es[0].Text != "the plan" {
		t.Fatalf("the text must stay readable without the file: %+v", es)
	}
}

func TestAMachineSetToKeepFilesServesThemAfterTheAuthorIsGone(t *testing.T) {
	t.Parallel()
	w := room("A", "B", "K")
	w.SetFileMode("K", Keep)
	m, h := sendFile(t, w, "A", "B", "for B only", "notes.txt", "hello B")
	pull(t, w, "K", "A")
	if !w.HoldsAnyOf("K", h) {
		t.Fatal("the keeper did not fetch the file")
	}
	pull(t, w, "B", "A")
	if w.HoldsAnyOf("B", h) {
		t.Fatal("a machine not set to keep fetched the file")
	}
	w.DiskLost("A")
	pull(t, w, "B", "K")
	shownTo(t, w, "B")
	if r := must(fetch(w, "B", m, h, "K")); !r.Complete {
		t.Fatalf("from the keeper %+v", r)
	}
}
