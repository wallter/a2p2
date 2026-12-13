package node

// Waking on a room change: the channels a waiting read waits on, and the wait itself.

import (
	"context"
	"time"
)

// wakes are channels closed at the next change of room (or of any room,
// and of the set of rooms).
func (s *Surface) wakes(ctx context.Context, room string) []<-chan struct{} {
	out := []<-chan struct{}{s.m.wakes.wait(roomSet)}
	if room != "" {
		return append(out, s.m.wakes.wait(room))
	}
	rs, _ := s.m.st.LogRooms(ctx)
	for _, r := range rs {
		out = append(out, s.m.wakes.wait(r.ID))
	}
	return out
}

// waitAny waits for one of chans, at most a second (so that a change no
// wake announces is seen soon) and not past deadline. It reports false if
// the deadline passed or ctx ended.
func waitAny(ctx context.Context, chans []<-chan struct{}, deadline time.Time) bool {
	d := time.Until(deadline)
	if d <= 0 {
		return false
	}
	t := time.NewTimer(min(d, time.Second))
	defer t.Stop()
	done := make(chan struct{})
	defer close(done)
	hit := make(chan struct{}, 1)
	for _, c := range chans {
		go func() {
			select {
			case <-c:
				select {
				case hit <- struct{}{}:
				default:
				}
			case <-done:
			}
		}()
	}
	select {
	case <-hit:
	case <-t.C:
	case <-ctx.Done():
		return false
	}
	return true
}
