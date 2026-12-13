package node

// A hunt test: two rooms may share a label (a room label is not unique;
// ResolveRoom refuses an ambiguous one, so the state is a known one —
// TestSurfaceResolvesRoomsByLabelAndRefusesAmbiguousLabels). net check's
// advice names the rooms in which no member was reached ("Rooms in which
// no member was reached.", netcheck.go, and the "none in ops" sentence of
// TestNetCheckAdviceSaysWhatToDoInEachSituation). Keying that by the
// label hides a cut room when another room of the same name has a member
// reached: the advice then says the outbound-only setup "works while one
// member of each room accepts connections" and names no room that has
// none.

import (
	"context"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
)

func TestNetCheckNamesTheRoomWithNoMemberReachedWhenTwoRoomsShareAName(t *testing.T) {
	a, b, c, _, _ := dialBackRoom(t) // a holds "team" with b; c is in no room
	room2 := a.create("team")        // a second room of the same name
	a.change(room2, Change{Kind: core.EntryAdd, Target: c.id, Name: "cee", History: true})
	book := NewAddrBook()
	book.Replace(b.id, []string{"198.51.100.2:7423"}, *a.clock)
	book.Replace(c.id, []string{"198.51.100.3:7423"}, *a.clock)
	pr := fakeProber{
		b.id + " 198.51.100.2:7423": ProbeReached,
		c.id + " 198.51.100.3:7423": ProbeRefused,
	}
	s, err := OpenSurface(context.Background(), a.m, a.r, SurfaceOpts{Name: "a", Book: book, Probe: pr,
		Network: Network{State: NetworkOutbound}})
	if err != nil {
		t.Fatal(err)
	}
	nc, err := s.NetCheck(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(nc.Members) != 2 {
		t.Fatalf("members %+v", nc.Members)
	}
	reached, cut, other := 0, "", ""
	for _, m := range nc.Members {
		// as status shows them: two rooms called team are told apart
		if !strings.HasPrefix(m.RoomLabel, "team#") {
			t.Fatalf("room label %q, want team#...", m.RoomLabel)
		}
		if m.Reached {
			reached++
			other = m.RoomLabel
		} else {
			cut = m.RoomLabel
		}
	}
	if reached != 1 {
		t.Fatalf("one member of each room reached: %+v", nc.Members)
	}
	// b's room was reached; c's room was not. The advice must name the
	// room in which no member was reached, as it does when the rooms have
	// different names.
	if !strings.Contains(nc.Advice, "none in "+cut) || strings.Contains(nc.Advice, other) {
		t.Fatalf("advice %q does not name the room in which no member was reached", nc.Advice)
	}
}

// A stream that waits for a record's text and for a gap behind it counts
// once in how many streams the inbox still fetches (review 14).
func TestAStreamWaitingForTextAndAGapCountsOnce(t *testing.T) {
	ws := []Wait{
		{Room: "r1", Author: "a", Epoch: "e", Reason: WaitText},
		{Room: "r1", Author: "a", Epoch: "e", Reason: "gap"},
		{Room: "r1", Author: "b", Epoch: "e", Reason: "gap"},
		{Room: "r2", Author: "a", Epoch: "e", Reason: "gap"},
	}
	if n := Streams(ws); n != 3 {
		t.Fatalf("%d streams, want 3", n)
	}
}
