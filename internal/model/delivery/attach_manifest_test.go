package delivery

import (
	"testing"
)

func TestAManifestThatMatchesItsHashButIsInvalidIsInvalidForGoodAndNothingIsFetched(t *testing.T) {
	t.Parallel()
	w := room("A", "B", "C")
	h := hashBody("x")
	man := encodeManifest("s", []FileRef{{Name: "huge", Size: MaxFileSize + 1, Hash: h}})
	m := must(w.send("A", "a", Msg{Body: "huge"}, hashBody(man)))
	w.anyFiles = true
	w.Machine("A").commitBlob(hashBody(man), man, m)
	w.Machine("A").commitBlob(h, "x", m)
	pull(t, w, "B", "A")
	es := shownTo(t, w, "B")
	if len(es) != 1 || es[0].FilesPending || es[0].Files != nil {
		t.Fatalf("entry %+v", es)
	}
	wantState(t, w, "B", m, h, FileListInvalid)
	if w.HoldsAnyOf("B", hashBody(man)) {
		t.Fatal("an invalid manifest is kept")
	}
	before := len(w.Transfers())
	if _, err := fetch(w, "B", m, h, "A"); err == nil || len(w.Transfers()) != before {
		t.Fatalf("a file of an invalid manifest was fetched: %v", err)
	}
	pull(t, w, "B", "A")
	pull(t, w, "B", "C")
	if len(w.Transfers()) != before {
		t.Fatal("an invalid manifest was fetched again")
	}
}

func TestAManifestThatDoesNotArriveIsUnavailableAfterBoundedTriesUntilAskedAgain(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	m, h := sendFile(t, w, "A", "B", "x", "x", "xyz")
	man := manifestHash(w, "A", m)
	a := w.Machine("A").st.files
	delete(a.held, man)
	delete(a.disk, blobPath(man))
	for i := 0; i < ListTries; i++ {
		pull(t, w, "B", "A")
	}
	wantState(t, w, "B", m, h, FileListUnavailable)
	pull(t, w, "B", "A")
	if fails := w.Machine("B").st.files.lists[pkey{m, man}].fails; fails != ListTries {
		t.Fatalf("asked again without being told to: %d", fails)
	}
	w.AskList("B", m)
	wantState(t, w, "B", m, h, FileListPending)
}

func TestAVoidedAuthorsFilesAreDeleted(t *testing.T) {
	t.Parallel()
	w := room("A", "B", "C")
	m, h := sendFile(t, w, "C", "", "from C", "c.txt", "ccc")
	pull(t, w, "B", "C")
	shownTo(t, w, "B")
	must(fetch(w, "B", m, h, "C"))
	if err := w.VoidAdmission("C", "B"); err != nil {
		t.Fatal(err)
	}
	if w.HoldsAnyOf("B", h) || len(w.Machine("B").st.files.disk) != 0 {
		t.Fatal("B keeps the file of a voided author")
	}
}

func TestANarrowerGrantLearnedLaterDropsTheFilesItHides(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	m, h := sendFile(t, w, "A", "", "early", "e.txt", "eee")
	pull(t, w, "B", "A")
	must(w.Admit("D", "A", true, "d"))
	pull(t, w, "D", "A")
	showThread(t, w, "D", m)
	must(fetch(w, "D", m, h, "A"))
	must(w.Grant("D", "B", false))
	if w.HoldsAnyOf("D", h) || w.HoldsAnyOf("D", manifestHash(w, "D", m)) {
		t.Fatal("D keeps a file its narrower permission hides")
	}
}
