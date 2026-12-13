package node

// A hunt test: DESIGN 11 (docs/design/11a-net-check.md, "Members that
// connect in", lines 94-95) makes a member's pinned connection show
// "reachable by peers: yes" while it "connected in within the last 10
// minutes", and Reach.ConnectedIn is "the current members whose pinned
// connection to this machine's listener completed within InboundFor"
// (reach.go:45-46). Get (reach.go:133-140) filters with
// now.Sub(at) >= InboundFor, which also lets a connection dated after
// now through: when the clock steps back (NTP, a laptop waking — the
// store orders its observations by request order for the same reason,
// "the clock, which can step back", store/pull.go:536), the connection
// counts with a negative age: reach is yes on a connection that has not
// happened yet, shown as "connected in -3600 s ago" (agoText,
// reach.go:158-163), for as long as the clock stays back.

import (
	"strings"
	"testing"
	"time"
)

func TestClockStepBackDoesNotMakeAFutureConnectionCount(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	r := NewReacher(&fakeDialBack{}, ReachOpts{Now: func() time.Time { return now },
		Members: func() []string { return []string{"m1"} },
		Addrs:   func() []string { return []string{"127.0.0.1:17423"} }})
	r.ConnectedIn("m1", "127.0.0.1:17423") // a member connects in at 12:00
	now = now.Add(-time.Hour)              // the clock steps back to 11:00
	got := r.Get()
	if got.State != ReachUnknown || len(got.ConnectedIn) != 0 {
		t.Fatalf("a connection dated after now counts: %+v", got)
	}
	if strings.Contains(got.Why, "-") {
		t.Fatalf("why %q shows a negative time", got.Why)
	}
}
