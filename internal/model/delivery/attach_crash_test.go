package delivery

import (
	"errors"
	"testing"
)

func TestACrashBetweenWritingAFileAndItsRowLeavesNothingAfterTheRestart(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	m, h := sendFile(t, w, "A", "B", "x", "x", "xyz")
	pull(t, w, "B", "A")
	shownTo(t, w, "B")
	w.FailFiles("B", "rename")
	fetch(w, "B", m, h, "A")
	if !w.Machine("B").st.files.disk[blobPath(h)] || w.Machine("B").st.files.held[h] != nil {
		t.Fatal("the injected crash did not happen where it should")
	}
	w.Crash("B")
	if w.HoldsAnyOf("B", h) {
		t.Fatal("the restart left a file no row names")
	}
	if r := must(fetch(w, "B", m, h, "A")); !r.Complete {
		t.Fatalf("again after the restart: %+v", r)
	}
}

func TestACrashBetweenDroppingAFileAndDeletingItCompletesTheDeletionAtTheRestart(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	m, h := sendFile(t, w, "A", "B", "x", "x", "xyz")
	pull(t, w, "B", "A")
	shownTo(t, w, "B")
	must(fetch(w, "B", m, h, "A"))
	must(w.Withdraw("A", "a", m))
	w.FailFiles("B", "commit")
	pull(t, w, "B", "A")
	f := w.Machine("B").st.files
	if f.held[h] != nil || !f.disk[blobPath(h)] || len(f.queue) == 0 {
		t.Fatal("the injected crash did not happen where it should")
	}
	w.Crash("B")
	if w.HoldsAnyOf("B", h) || len(w.Machine("B").st.files.disk) != 0 {
		t.Fatal("the restart did not finish the deletion")
	}
}

func TestAWantGoesOnlyToTheMessagesAuthorNeverToAnotherHolder(t *testing.T) {
	t.Parallel()
	w := room("A", "B", "C")
	m, h := sendFile(t, w, "A", "", "for all", "f.txt", "ffff")
	pull(t, w, "C", "A")
	shownTo(t, w, "C")
	must(fetch(w, "C", m, h, "A"))
	w.SetFileMode("B", FilesOff)
	pull(t, w, "B", "A")
	shownTo(t, w, "B")
	outboundOnly(w, "A", "C")
	w.Sleep("A")
	if _, err := fetch(w, "B", m, h, "C"); !errors.Is(err, ErrNoDial) {
		t.Fatalf("%v", err)
	}
	if w.Machine("B").st.files.wanting(pkey{m, h}) {
		t.Fatal("B wants from a machine that is not the author")
	}
	before := len(w.Transfers())
	pull(t, w, "C", "B")
	if len(w.Transfers()) != before || w.HoldsAnyOf("B", h) {
		t.Fatal("a holder that is not the author was asked to upload")
	}
}

func TestAnUploadFromAMachineThatIsNotTheAuthorIsRefused(t *testing.T) {
	t.Parallel()
	w := room("A", "B", "C")
	outboundOnly(w, "A")
	m, h := sendFile(t, w, "A", "", "x", "x", "xyz")
	w.Machine("A").NoInbound = false
	pull(t, w, "C", "A")
	shownTo(t, w, "C")
	must(fetch(w, "C", m, h, "A"))
	pull(t, w, "B", "A")
	w.Machine("A").NoInbound = true
	shownTo(t, w, "B")
	if _, err := fetch(w, "B", m, h, "A"); !errors.Is(err, ErrNoDial) {
		t.Fatalf("%v", err)
	}
	w.upload(w.Machine("C"), w.Machine("B"), pkey{m, h})
	if w.HoldsAnyOf("B", h) {
		t.Fatal("B took an upload from a machine that is not the author")
	}
	pull(t, w, "A", "B")
	if !w.HoldsAnyOf("B", h) {
		t.Fatal("the author's upload was refused")
	}
}

func TestAWantTheAuthorDoesNotAnswerLapsesAndTheReaderIsToldUnavailable(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	outboundOnly(w, "A")
	m, h := sendFile(t, w, "A", "B", "x", "x", "xyz")
	pull(t, w, "A", "B")
	must(w.Pull("A", "B", PullOpt{Offer: true}))
	shownTo(t, w, "B")
	fetch(w, "B", m, h, "A")
	wantState(t, w, "B", m, h, FileComing)
	w.TamperFiles(func(MachineID, string, string) string { return "xyZ" })
	for i := 0; i < WantTries; i++ {
		pull(t, w, "A", "B")
	}
	wantState(t, w, "B", m, h, FileUnavailable)
	w.TamperFiles(nil)

	w2 := room("A", "S", "R")
	outboundOnly(w2, "A", "R")
	m2, h2 := sendFile(t, w2, "A", "R", "y", "y", "yyy")
	pull(t, w2, "A", "S")
	must(w2.Pull("A", "S", PullOpt{Offer: true}))
	pull(t, w2, "R", "S")
	shownTo(t, w2, "R")
	if _, err := fetch(w2, "R", m2, h2, "S"); !errors.Is(err, ErrNotYet) {
		t.Fatalf("%v", err)
	}
	w2.Advance(WantLife)
	if _, err := fetch(w2, "R", m2, h2, "S"); !errors.Is(err, ErrNotHeldFile) {
		t.Fatalf("after the job lapsed: %v", err)
	}
	if fi := wantState(t, w2, "R", m2, h2, FileUnavailable); fi.Holders[0].Answer != AnsGaveUp {
		t.Fatalf("holders %+v", fi.Holders)
	}
}

func TestAnEditDropsThePartOfACarryJobForTheVersionItReplaced(t *testing.T) {
	t.Parallel()
	w := room("A", "S", "R")
	outboundOnly(w, "A", "R")
	m, h := sendFile(t, w, "A", "R", "y", "y", "yyy")
	pull(t, w, "A", "S")
	must(w.Pull("A", "S", PullOpt{Offer: true}))
	pull(t, w, "R", "S")
	shownTo(t, w, "R")
	if _, err := fetch(w, "R", m, h, "S"); !errors.Is(err, ErrNotYet) {
		t.Fatalf("%v", err)
	}
	f := w.Machine("S").st.files
	k := pkey{m, h}
	if !f.wanting(k) {
		t.Fatal("no carry job")
	}
	f.partial[k] = &partHeld{data: "y", size: 3}
	f.disk[partPath(k)] = true
	n := must(w.ReplaceWithFiles("A", ag("A"), m, "y, edited", "sha384:"+h))
	must(w.Decide("A", n, true))
	must(w.Pull("A", "S", PullOpt{Offer: true}))
	if f.wanting(k) || f.partial[k] != nil {
		t.Fatalf("after the edit: want %v part %v", f.wanting(k), f.partial[k] != nil)
	}
}

func TestACrashBeforeASendsBytesAreStoredPublishesNothing(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	w.PutLocalFile("A", "f", "abc")
	n := must(w.SendFiles("A", "a", Msg{Body: "x"}, "f"))
	w.FailFiles("A", "rename")
	if _, err := w.Decide("A", n, true); !errors.Is(err, ErrStopped) {
		t.Fatalf("%v", err)
	}
	w.Crash("A")
	if r := pull(t, w, "B", "A"); r.Stored != 0 {
		t.Fatalf("a send without its bytes was published: %+v", r)
	}
	if len(w.Machine("A").st.files.held) != 0 || w.Machine("A").st.files.disk[blobPath(hashBody("abc"))] {
		t.Fatal("bytes or rows of an unpublished send remain")
	}
	m := must(w.Decide("A", n, true))
	pull(t, w, "B", "A")
	shownTo(t, w, "B")
	must(fetch(w, "B", m, hashBody("abc"), "A"))
}

func TestAQueuedDeletionNeverRemovesBytesALiveRowNames(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	m, h := sendFile(t, w, "A", "B", "x", "x", "xyz")
	f := w.Machine("A").st.files
	f.queue = append(f.queue, blobPath(h))
	f.flush()
	if !f.disk[blobPath(h)] || f.held[h] == nil {
		t.Fatal("the queue removed bytes a live row names")
	}
	f.queue = append(f.queue, blobPath(h))
	w.Crash("A")
	if !w.Machine("A").st.files.disk[blobPath(h)] {
		t.Fatal("the restart removed bytes a live row names")
	}
	pull(t, w, "B", "A")
	shownTo(t, w, "B")
	must(fetch(w, "B", m, h, "A"))
}

func TestACrashWhileWritingAnAgentsCopyLeavesNoTemporaryFile(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	m, h := sendFile(t, w, "A", "B", "x", "x", "xyz")
	pull(t, w, "B", "A")
	shownTo(t, w, "B")
	w.FailFiles("B", "copy")
	if _, err := fetch(w, "B", m, h, "A"); !errors.Is(err, ErrStopped) {
		t.Fatalf("%v", err)
	}
	w.Crash("B")
	for p := range w.Machine("B").st.files.disk {
		if p != blobPath(h) && p != blobPath(manifestHash(w, "B", m)) {
			t.Fatalf("left on disk: %s", p)
		}
	}
	must(fetch(w, "B", m, h, "A"))
	if !w.CopyFor("B", "b", m, h) {
		t.Fatal("no copy after the restart")
	}
}

func TestKeepingAFileFailsIfTheReplacedVersionChangesBeforeApproval(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	m, h := sendFile(t, w, "A", "B", "v0", "a.txt", "aaa")
	n := must(w.ReplaceWithFiles("A", "a", m, "v1", "sha384:"+h))
	must(w.Replace("A", "a", m, "v1 without files"))
	if w.Staged("A") || w.Waiting(n) {
		t.Fatal("staging outlives the version it was asked against")
	}
	if _, err := w.Decide("A", n, true); err == nil {
		t.Fatal("an approval resurrected a dropped file")
	}
	if w.HoldsAnyOf("A", h) {
		t.Fatal("the dropped file's bytes are back")
	}
	if _, err := w.ReplaceWithFiles("A", "a", m, "v2", "sha384:"+h); !errors.Is(err, ErrNotHeld) {
		t.Fatalf("keeping bytes not held for the version replaced: %v", err)
	}
}

func TestBytesKeptForAPendingReplacementEndWithTheOldVersionsExpiry(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	m, h := sendFile(t, w, "A", "B", "v0", "a.txt", "aaa")
	pull(t, w, "B", "A")
	shownTo(t, w, "B")
	must(fetch(w, "B", m, h, "A"))
	w.Advance(20 * Day)
	n := must(w.ReplaceWithFiles("A", "a", m, "v1", "sha384:"+h))
	must(w.Decide("A", n, true))
	a := w.Machine("A")
	v1 := a.winner(a.get(m)).rec.Manifest
	delete(a.st.files.held, v1)
	delete(a.st.files.disk, blobPath(v1))
	pull(t, w, "B", "A")
	if _, known := w.ManifestOf("B", m); known {
		t.Fatal("setup: B has the new list")
	}
	if !w.HoldsAnyOf("B", h) {
		t.Fatal("the pending replacement dropped a file it may still list")
	}
	w.Sleep("A")
	w.Advance(10*Day + Hour)
	if w.HoldsAnyOf("B", h) {
		t.Fatal("bytes kept for a pending replacement outlived the old version")
	}
}
