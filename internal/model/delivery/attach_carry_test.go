package delivery

import (
	"errors"
	"testing"
)

func TestInARoomWithOneListenerAFileFromAnOutboundOnlyAuthorReachesAnOutboundOnlyReader(t *testing.T) {
	t.Parallel()
	w := room("A", "S", "R")
	outboundOnly(w, "A", "R")
	m, h := sendFile(t, w, "A", "R", "from the laptop", "diff.patch", "--- a\n+++ b\n")
	pull(t, w, "A", "S")
	must(w.Pull("A", "S", PullOpt{Offer: true}))
	if _, known := w.ManifestOf("S", m); !known {
		t.Fatal("S did not get the list from the outbound-only author")
	}
	pull(t, w, "R", "S")
	if _, known := w.ManifestOf("R", m); !known {
		t.Fatal("R did not get the list from S")
	}
	shownTo(t, w, "R")
	if _, err := fetch(w, "R", m, h, "A"); !errors.Is(err, ErrNoDial) {
		t.Fatalf("R cannot dial A: %v", err)
	}
	if _, err := fetch(w, "R", m, h, "S"); !errors.Is(err, ErrNotYet) {
		t.Fatalf("S should carry the file: %v", err)
	}
	wantState(t, w, "R", m, h, FileComing)
	pull(t, w, "A", "S")
	if r := must(fetch(w, "R", m, h, "S")); !r.Complete {
		t.Fatalf("R after the upload: %+v", r)
	}
	if b, _ := w.FileBytes("R", h); b != "--- a\n+++ b\n" {
		t.Fatalf("bytes %q", b)
	}
	for _, tr := range w.Transfers() {
		if !tr.Permitted || !tr.Keeps {
			t.Fatalf("transfer %+v", tr)
		}
	}
}

func TestAReaderThatListensGetsAFileFromAnOutboundOnlyAuthorByUpload(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	outboundOnly(w, "A")
	m, h := sendFile(t, w, "A", "B", "for B", "b.txt", "bee")
	pull(t, w, "A", "B")
	must(w.Pull("A", "B", PullOpt{Offer: true}))
	shownTo(t, w, "B")
	if _, err := fetch(w, "B", m, h, "A"); !errors.Is(err, ErrNoDial) {
		t.Fatalf("%v", err)
	}
	wantState(t, w, "B", m, h, FileComing)
	pull(t, w, "A", "B")
	if r := must(fetch(w, "B", m, h, "A")); !r.Local {
		t.Fatalf("after the upload the file should be here: %+v", r)
	}
}

func TestWithCarryOffTheListenerAnswersNotHeldAndTheFileStaysUnavailable(t *testing.T) {
	t.Parallel()
	w := room("A", "S", "R")
	outboundOnly(w, "A", "R")
	w.SetFileMode("S", FilesOff)
	m, h := sendFile(t, w, "A", "R", "x", "x.txt", "xx")
	pull(t, w, "A", "S")
	must(w.Pull("A", "S", PullOpt{Offer: true}))
	pull(t, w, "R", "S")
	shownTo(t, w, "R")
	if _, err := fetch(w, "R", m, h, "S"); !errors.Is(err, ErrNotHeldFile) {
		t.Fatalf("carry off: %v", err)
	}
	pull(t, w, "A", "S")
	if w.HoldsAnyOf("S", h) {
		t.Fatal("S took the file with carry off")
	}
	wantState(t, w, "R", m, h, FileUnavailable)
}

func TestAListenerOverItsBudgetDoesNotCarryAFile(t *testing.T) {
	t.Parallel()
	w := room("A", "S", "R")
	outboundOnly(w, "A", "R")
	w.SetFileBudget("S", 150)
	m, h := sendFile(t, w, "A", "R", "big", "big", string(make([]byte, 200)))
	pull(t, w, "A", "S")
	must(w.Pull("A", "S", PullOpt{Offer: true}))
	pull(t, w, "R", "S")
	shownTo(t, w, "R")
	if _, err := fetch(w, "R", m, h, "S"); !errors.Is(err, ErrNotHeldFile) {
		t.Fatalf("over budget: %v", err)
	}
	pull(t, w, "A", "S")
	if w.HoldsAnyOf("S", h) {
		t.Fatal("S took a file over its budget")
	}
}

func TestAListenerThatMayNotReadTheTextNeitherCarriesNorReceivesTheFile(t *testing.T) {
	t.Parallel()
	w := room("A", "R")
	outboundOnly(w, "A", "R")
	m, h := sendFile(t, w, "A", "R", "before S", "s.txt", "secret")
	w.Machine("A").NoInbound = false
	pull(t, w, "R", "A")
	w.Machine("A").NoInbound = true
	must(w.Admit("S", "R", false, "s"))
	pull(t, w, "A", "S")
	must(w.Pull("A", "S", PullOpt{Offer: true}))
	must(w.Pull("R", "S", PullOpt{Offer: true}))
	if _, known := w.ManifestOf("S", m); known || w.HoldsAnyOf("S", manifestHash(w, "S", m)) {
		t.Fatal("a listener without history got the list")
	}

	if _, err := w.fetch(w.Machine("R"), m, h, "S", FetchOpt{}); !errors.Is(err, ErrNotHeldFile) {
		t.Fatalf("%v", err)
	}
	if w.Machine("S").st.files.wanting(pkey{m, h}) {
		t.Fatal("S wants a file it may not read")
	}
}

func TestAnUploadNobodyAskedForIsRefused(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	m, h := sendFile(t, w, "A", "B", "x", "x", "xyz")
	pull(t, w, "B", "A")
	w.upload(w.Machine("A"), w.Machine("B"), pkey{m, h})
	if w.HoldsAnyOf("B", h) {
		t.Fatal("B took bytes it did not ask for")
	}
}
