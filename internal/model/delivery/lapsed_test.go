package delivery

import "testing"

func TestARoomWidePostIsMailForThreeDaysAndABriefOrAReplyStays(t *testing.T) {
	t.Parallel()
	w := levelRoom()
	root := post(w, Msg{Body: "post"})
	post(w, Msg{Body: "brief", To: []Addr{{"A", "a"}}})
	post(w, Msg{Body: "reply", Parent: root, Everyone: true})
	pull(t, w, "A", "B")
	shown, err := w.List("A", "a")
	if err != nil {
		t.Fatal(err)
	}
	w.Advance(RoomWideFor)
	wantTexts(t, readAs(t, w, "A", "a"), "shown:brief shown:reply")
	if ok, err := w.Confirm("A", "a", shown.Entries[:1]); err != nil || !ok[0] {
		t.Fatalf("the post shown before it lapsed: %v %v", ok, err)
	}
	post(w, Msg{Body: "later"})
	pull(t, w, "A", "B")
	wantTexts(t, readAs(t, w, "A", "a"), "shown:later")
}

func TestAPostWrittenThreeDaysAgoIsNoMailWhenItArrivesUnlessItsAuthorsClockIsAhead(t *testing.T) {
	t.Parallel()
	w := levelRoom()
	post(w, Msg{Body: "old"})
	w.SetSkew("B", Day)
	post(w, Msg{Body: "old, by a fast clock"})
	w.Advance(RoomWideFor)
	pull(t, w, "A", "B")
	wantTexts(t, readAs(t, w, "A", "a"), "shown:old, by a fast clock")
}

func TestAnAgentIsToldOfTheEndOfAMessageItWasShownWhateverItConfirmsFirst(t *testing.T) {
	t.Parallel()
	w := levelRoom()
	gone := post(w, Msg{Body: "gone", To: []Addr{{"A", "a"}}})
	edited := post(w, Msg{Body: "v0"})
	pull(t, w, "A", "B")
	page, err := w.List("A", "a")
	if err != nil {
		t.Fatal(err)
	}
	w.Advance(RoomWideFor)
	if _, err := w.Withdraw("B", "b", gone); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Replace("B", "b", edited, "v1"); err != nil {
		t.Fatal(err)
	}
	post(w, Msg{Body: "after"})
	pull(t, w, "A", "B")
	v, err := w.List("A", "a")
	if err != nil {
		t.Fatal(err)
	}
	wantTexts(t, v.Entries, "withdrawn: replaced:v1 shown:after")
	for _, es := range [][]Entry{v.Entries[2:], page.Entries} {
		if ok, err := w.Confirm("A", "a", es); err != nil || !ok[0] {
			t.Fatalf("%v %v", ok, err)
		}
	}
	wantTexts(t, readAs(t, w, "A", "a"), "withdrawn:(late) replaced:v1(late)")
	wantTexts(t, readAs(t, w, "A", "a"), "")
}

func TestAMessageTheCursorPassedWhileItWasListedIsNotRecordedAsShown(t *testing.T) {
	t.Parallel()
	w := levelRoom()
	post(w, Msg{Body: "other", To: []Addr{{"A", "a"}}})
	pull(t, w, "A", "B")
	other, err := w.List("A", "a")
	if err != nil {
		t.Fatal(err)
	}
	gone := post(w, Msg{Body: "gone", To: []Addr{{"A", "a"}}})
	pull(t, w, "A", "B")
	page, err := w.Inbox("A", "a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Withdraw("B", "b", gone); err != nil {
		t.Fatal(err)
	}
	pull(t, w, "A", "B")
	if err := w.Seen("A", "a", other.Entries); err != nil {
		t.Fatal(err)
	}
	if err := w.Listed("A", "a", page.Entries); err != nil {
		t.Fatal(err)
	}
	if ok, err := w.Confirm("A", "a", page.Entries[1:]); err != nil || ok[0] {
		t.Fatalf("confirmed a message no read showed: %v %v", ok, err)
	}
	wantTexts(t, readAs(t, w, "A", "a"), "")
}

func TestAnEditOfAShownPostTheCursorPassedIsToldThoughTheClockWasSetBack(t *testing.T) {
	t.Parallel()
	w := levelRoom()
	id := post(w, Msg{Body: "v0"})
	pull(t, w, "A", "B")
	if _, err := w.List("A", "a"); err != nil {
		t.Fatal(err)
	}
	w.Advance(RoomWideFor)
	post(w, Msg{Body: "brief", To: []Addr{{"A", "a"}}})
	pull(t, w, "A", "B")
	wantTexts(t, readAs(t, w, "A", "a"), "shown:brief")
	w.SetSkew("A", -2*Hour)
	w.SetSkew("B", -2*Hour)
	if _, err := w.Replace("B", "b", id, "v1"); err != nil {
		t.Fatal(err)
	}
	pull(t, w, "A", "B")
	wantTexts(t, readAs(t, w, "A", "a"), "replaced:v1")
	wantTexts(t, readAs(t, w, "A", "a"), "")
}

func TestAMessageWithdrawnTwiceIsToldOnce(t *testing.T) {
	t.Parallel()
	for _, between := range []bool{false, true} {
		w := levelRoom()
		id := post(w, Msg{Body: "gone", To: []Addr{{"A", "a"}}})
		pull(t, w, "A", "B")
		if _, err := w.List("A", "a"); err != nil {
			t.Fatal(err)
		}
		want := "withdrawn:"
		for i := range 2 {
			if _, err := w.Withdraw("B", "x", id); err != nil {
				t.Fatal(err)
			}
			if between || i == 1 {
				pull(t, w, "A", "B")
				wantTexts(t, readAs(t, w, "A", "a"), want)
				want = ""
			}
		}
		wantTexts(t, readAs(t, w, "A", "a"), "")
	}
}
