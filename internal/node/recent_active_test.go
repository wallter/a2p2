package node

import (
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

func TestAnAgentActiveTodayIsRecentThoughItRegisteredLongAgo(t *testing.T) {
	t.Parallel()
	now := *lclock()
	all := []store.Agent{
		{ID: "old", LastSeen: now.Add(-24 * time.Hour)},
		{ID: "lead", LastSeen: now.Add(-8 * 24 * time.Hour), LastActive: now},
		{ID: "gone", LastSeen: now.Add(-9 * 24 * time.Hour), LastActive: now.Add(-8 * 24 * time.Hour)},
	}
	got, omitted := RecentAgents(all, now, 1)
	if len(got) != 1 || got[0].ID != "lead" || omitted != 2 {
		t.Fatalf("limit 1: %+v, %d omitted", got, omitted)
	}
	got, omitted = RecentAgents(all, now, 25)
	if len(got) != 2 || got[0].ID != "lead" || got[1].ID != "old" || omitted != 1 {
		t.Fatalf("limit 25: %+v, %d omitted", got, omitted)
	}
}
