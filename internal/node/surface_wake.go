package node

import (
	"context"
	"time"
)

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
