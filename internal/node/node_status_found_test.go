package node

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/core"
)

func TestStatusWritersOfCurrentMembersSurviveRemovedMachinesFlood(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	b.pin(room, a)
	b.pull(room, a)

	a.register("alice")
	a.send(room, "alice", "hello")

	for i := 0; i < maxWriters+1; i++ {
		label := fmt.Sprintf("bot%02d", i)
		b.register(label)
		b.send(room, label, "noise")
	}
	for _, rec := range b.records(room) {
		a.take(rec)
	}

	a.change(room, Change{Kind: core.EntryRemove, Target: b.id})
	s, err := OpenSurface(context.Background(), a.m, a.r, SurfaceOpts{Name: "a", Book: addrbook.NewBook()})
	if err != nil {
		t.Fatal(err)
	}
	sv, err := s.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ms := a.state(room).Members; len(ms) != 1 || ms[0] != a.id {
		t.Fatalf("members after the removal = %v, want a alone", ms)
	}
	ws := sv.Writers[room]
	if len(ws) != 1 || ws[0].Node != a.id || !strings.Contains(ws[0].Agent, "alice") {
		t.Fatalf("writers of the room after b's removal = %+v, want a's agent alice, the only current member seen writing", ws)
	}
}
