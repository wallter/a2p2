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
