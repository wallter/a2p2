package main

import (
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func TestShortStatusLeavesOutTheListenersOfHiddenAgents(t *testing.T) {
	now := time.Date(2026, 4, 9, 9, 0, 0, 0, time.UTC)
	full := map[string]node.Listener{"here": {}, "gone": {}}
	st := localapi.Status{
		Agents: []store.Agent{
			{ID: "here", Label: "here", LastSeen: now, LastActive: now},
			{ID: "gone", Label: "gone", LastSeen: now.Add(-node.IdleAfter - time.Hour), LastActive: now.Add(-node.IdleAfter - time.Hour)},
		},
		Listeners: full,
	}
	got := shorten(st, now)
	if _, ok := got.Listeners["here"]; !ok || len(got.Listeners) != 1 || got.AgentsOmitted != 1 {
		t.Fatalf("listeners %v, %d agents left out", got.Listeners, got.AgentsOmitted)
	}
	if len(full) != 2 {
		t.Fatal("the full status was changed")
	}
}
