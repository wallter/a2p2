package node

import (
	"strings"
	"testing"
	"time"
)

func TestClockStepBackDoesNotMakeAFutureConnectionCount(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	r := NewReacher(&fakeDialBack{}, ReachOpts{Now: func() time.Time { return now },
		Members: func() []string { return []string{"m1"} },
		Addrs:   func() []string { return []string{"127.0.0.1:17423"} }})
	r.ConnectedIn("m1", "127.0.0.1:17423")
	now = now.Add(-time.Hour)
	got := r.Get()
	if got.State != ReachUnknown || len(got.ConnectedIn) != 0 {
		t.Fatalf("a connection dated after now counts: %+v", got)
	}
	if strings.Contains(got.Why, "-") {
		t.Fatalf("why %q shows a negative time", got.Why)
	}
}
