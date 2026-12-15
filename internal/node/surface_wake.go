package node

import (
	"context"
	"time"
)

// An empty walk can change without a write when a record expires. Keep
// only the earliest such boundary. If text has expired by the clock alone,
// keep looking each second in case the clock moves back before pruning.
type inboxExpiry struct {
	next      time.Time
	clockOnly bool
}

func (e *inboxExpiry) merge(other inboxExpiry) {
	e.clockOnly = e.clockOnly || other.clockOnly
	if !other.next.IsZero() && (e.next.IsZero() || other.next.Before(e.next)) {
		e.next = other.next
	}
}

func (e inboxExpiry) stable(now time.Time) bool {
	return !e.clockOnly && (e.next.IsZero() || now.Before(e.next))
}

// waitUntil waits directly on the registered channel. A tick checks for
// unannounced changes. An unchanged empty inbox can keep its registration
// and timer instead of walking all rooms and records again.
func waitUntil(ctx context.Context, wake <-chan struct{}, deadline time.Time, unchanged func() bool) bool {
	d := time.Until(deadline)
	if d <= 0 {
		return false
	}
	t := time.NewTimer(min(d, time.Second))
	defer t.Stop()
	for {
		select {
		case <-wake:
			return true
		case <-ctx.Done():
			return false
		case <-t.C:
			if unchanged == nil || !unchanged() {
				return true
			}
			d = time.Until(deadline)
			if d <= 0 {
				return false
			}
			t.Reset(min(d, time.Second))
		}
	}
}
