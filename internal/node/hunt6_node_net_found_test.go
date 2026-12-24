package node

import (
	"context"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

func TestNetCheckNamesTheRoomWithNoMemberReachedWhenTwoRoomsShareAName(t *testing.T) {
	t.Parallel()
	a, b, c, _, _ := dialBackRoom(t)
	room2 := a.create("team")
	a.change(room2, Change{Kind: core.EntryAdd, Target: c.id, Name: "cee", History: true})
	book := addrbook.NewBook()
	book.Replace(b.id, []string{"198.51.100.2:7423"}, *a.clock)
	book.Replace(c.id, []string{"198.51.100.3:7423"}, *a.clock)
	pr := fakeProber{
		b.id + " 198.51.100.2:7423": wire.ProbeReached,
		c.id + " 198.51.100.3:7423": wire.ProbeRefused,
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

	if !strings.Contains(nc.Advice, "none in "+cut) || strings.Contains(nc.Advice, other) {
		t.Fatalf("advice %q does not name the room in which no member was reached", nc.Advice)
	}
}

func TestAStreamWaitingForTextAndAGapCountsOnce(t *testing.T) {
	t.Parallel()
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
