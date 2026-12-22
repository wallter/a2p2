package node

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

func TestAnAgentIsActiveWhileItWaitsOrForIdleAfterAndThePersonIsAlwaysListed(t *testing.T) {
	t.Parallel()
	now := *lclock()
	gone := now.Add(-IdleAfter)
	all := []store.Agent{
		{ID: "gone", Label: "gone", LastSeen: gone},
		{ID: "edge", Label: "edge", LastSeen: gone.Add(time.Second)},
		{ID: "waits", Label: "waits", LastSeen: gone.Add(-time.Hour), Listening: true},
		{ID: "human", Label: HumanLabel, LastSeen: gone.Add(-48 * time.Hour)},
	}
	for limit, want := range map[int][]string{25: {"waits", "edge", "human"}, 1: {"waits", "human"}, 0: {"human"}} {
		got, omitted := ActiveAgents(all, now, limit)
		var ids []string
		for _, a := range got {
			ids = append(ids, a.ID)
		}
		if !slices.Equal(ids, want) || omitted != len(all)-len(want) {
			t.Errorf("limit %d: %v, %d left out", limit, ids, omitted)
		}
	}
}

// Of another machine only its messages say that an agent is there; an agent
// of this one is also there when it reads.
func TestAWriterIsInactiveByItsMessagesAloneOnAnotherMachine(t *testing.T) {
	t.Parallel()
	a, b, s, room, lead, clock := quietRig(t)
	ctx := context.Background()
	a.register("far")
	a.send(room, "far", "hello")
	b.mustPull(room, a, PullOpts{})
	if _, err := s.Send(ctx, SendInput{Agent: lead, Room: room, Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	*clock = clock.Add(IdleAfter + time.Hour)
	if _, err := s.Register(ctx, "claude", "lead", ""); err != nil {
		t.Fatal(err)
	}
	info, err := s.r.roomInfo(room)
	if err != nil {
		t.Fatal(err)
	}
	ws, err := s.RoomWriters(ctx, []RoomInfo{info})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, w := range ws[room] {
		got[w.Agent] = w.Inactive
	}
	if len(got) != 2 || !got["far@"+short(a.id)] || got[lead] {
		t.Fatalf("inactive: %v", got)
	}
	// The page's list of writers marks them by the same rule.
	page, err := s.PageWriters(ctx, room)
	if err != nil || len(page) != 2 {
		t.Fatal(page, err)
	}
	for _, w := range page {
		if w.Inactive != (w.Node == a.id) {
			t.Fatalf("page writer %+v", w)
		}
	}
}

func TestAListeningAgentIsNotCutByTheListLimit(t *testing.T) {
	t.Parallel()
	now := *lclock()
	var all []store.Agent
	for i := range 25 {
		all = append(all, store.Agent{ID: fmt.Sprintf("busy%02d", i), LastSeen: now.Add(-time.Minute)})
	}
	all = append(all, store.Agent{ID: "watcher", LastSeen: now.Add(-4 * 24 * time.Hour), Listening: true})
	for _, limit := range []int{15, 25} {
		got, omitted := ActiveAgents(all, now, limit)
		if len(got) != limit || omitted != len(all)-limit || got[0].ID != "watcher" {
			t.Fatalf("limit %d: %d listed, %d left out, first %s", limit, len(got), omitted, got[0].ID)
		}
	}
}
