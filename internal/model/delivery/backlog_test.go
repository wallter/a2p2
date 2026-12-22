package delivery

import "testing"

func TestRoomWidePostsFromBeforeALateAgentThatArriveAfterItRegisteredAreNoMailForIt(t *testing.T) {
	t.Parallel()
	w := levelRoom()
	root := post(w, Msg{Body: "old room-wide"})
	post(w, Msg{Body: "old brief", To: []Addr{{"A", "w"}}})
	post(w, Msg{Body: "old reply", Parent: root, Everyone: true})
	w.Advance(2 * Hour)
	if err := w.Register("A", "w"); err != nil {
		t.Fatal(err)
	}
	w.SetSkew("B", -BacklogSlack)
	post(w, Msg{Body: "new, by a slow clock"})
	pull(t, w, "A", "B")
	wantTexts(t, readAs(t, w, "A", "w"), "shown:old brief shown:old reply shown:new, by a slow clock")
	wantTexts(t, readAs(t, w, "A", "w"), "")
	wantTexts(t, readAs(t, w, "A", "a"), "shown:old room-wide shown:old reply shown:new, by a slow clock")
}
