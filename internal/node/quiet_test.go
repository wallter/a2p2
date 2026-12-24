package node

import (
	"fmt"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

func TestRecentAgentsLeavesOutFinishedWorkersAndCountsThem(t *testing.T) {
	t.Parallel()
	now := *lclock()
	var all []store.Agent
	for i := range 5 {
		all = append(all, store.Agent{ID: fmt.Sprintf("old%d", i), LastSeen: now.Add(-IdleAfter - time.Duration(i)*time.Minute)})
	}
	all = append(all, store.Agent{ID: "edge", LastSeen: now.Add(-IdleAfter + time.Second)},
		store.Agent{ID: "me", LastSeen: now}, store.Agent{ID: "hour", LastSeen: now.Add(-time.Hour)})
	for _, tc := range []struct{ limit, want, omitted int }{{25, 3, 5}, {2, 2, 6}, {0, 0, 8}} {
		got, omitted := ActiveAgents(all, now, tc.limit)
		if len(got) != tc.want || omitted != tc.omitted {
			t.Fatalf("limit %d: %d listed, %d omitted", tc.limit, len(got), omitted)
		}
		for i, id := range []string{"me", "hour", "edge"}[:tc.want] {
			if got[i].ID != id {
				t.Fatalf("limit %d: %+v", tc.limit, got)
			}
		}
	}
	if all[0].ID != "old0" || all[6].ID != "me" {
		t.Fatal("the caller's list was reordered")
	}
}
