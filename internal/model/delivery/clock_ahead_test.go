package delivery

import "testing"

func TestAfterAClockAheadIsSetRightLaterMessagesArriveAndTheOthersInTheirTime(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	w.FutureSlack = Day
	one := send(t, w, "A", "B", "1")
	w.SetSkew("A", 3*Day)
	two, three := send(t, w, "A", "B", "2"), send(t, w, "A", "B", "3")
	w.SetSkew("A", 0)
	four, five := send(t, w, "A", "B", "4"), send(t, w, "A", "B", "5")
	w.Crash("A")
	six := send(t, w, "A", "B", "6")
	pull(t, w, "B", "A")
	for _, id := range []RecordID{one, four, five, six} {
		if !holdsText(w, "B", id) {
			t.Fatalf("B does not hold %v", w.Machine("A").get(id).rec.Pos())
		}
	}
	wantTexts(t, read(t, w, "B"), "shown:1 shown:4 shown:5 shown:6")
	for _, id := range []RecordID{two, three} {
		if w.Machine("B").get(id) != nil {
			t.Fatal("B took a record dated three days ahead")
		}
	}
	w.Advance(2*Day + Hour)
	pull(t, w, "B", "A")
	wantTexts(t, read(t, w, "B"), "shown:2(late) shown:3(late)")
	send(t, w, "A", "B", "7")
	pull(t, w, "B", "A")
	wantTexts(t, read(t, w, "B"), "shown:7") // a stream that continues all of them
	if n := len(w.Machine("A").ownHeads()); n != 1 {
		t.Fatalf("%d ends after the next send, want 1", n)
	}
}
