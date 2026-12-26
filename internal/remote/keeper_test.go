package remote

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// holds counts the links a Keeper opens; how each goes is up to the test.
type holds struct {
	mu   sync.Mutex
	at   []time.Time
	open []string
	hold func(ctx context.Context, n int) error
}

func (h *holds) Hold(ctx context.Context, c string) error {
	h.mu.Lock()
	h.at = append(h.at, time.Now())
	h.open = append(h.open, c)
	n := len(h.at)
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.open = slices.DeleteFunc(h.open, func(o string) bool { return o == c })
	}()
	return h.hold(ctx, n)
}

func (h *holds) state() (dials int, open string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	slices.Sort(h.open)
	return len(h.at), fmt.Sprint(h.open)
}

func untilEnd(ctx context.Context, _ int) error { <-ctx.Done(); return ErrUnreachable }

func TestTheKeeperAsksSeldomWhenTheOtherSideIsAwayTooOldOrRefuses(t *testing.T) {
	for _, c := range []struct {
		err          error
		first, later int // in the first hour and in the third
	}{{ErrUnreachable, 310, 80}, {ErrTooOld, 20, 10}, {ErrBusy, 20, 10}} {
		synctest.Test(t, func(t *testing.T) {
			h := &holds{hold: func(context.Context, int) error { return c.err }}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Hour)
			began := time.Now()
			defer cancel()
			Keeper{Granted: func() []string { return []string{"x"} }, Hold: h.Hold}.Run(ctx)
			in := func(hour int) (n int) {
				for _, at := range h.at {
					if int(at.Sub(began)/time.Hour) == hour {
						n++
					}
				}
				return n
			}
			if n := in(0); n < 7 || n > c.first {
				t.Errorf("%v: asked %d times in the first hour", c.err, n)
			}
			if n := in(2); n < 5 || n > c.later {
				t.Errorf("%v: asked %d times in the third hour", c.err, n)
			}
		})
	}
}

func TestTheKeeperOpensALinkAgainWithinSecondsAfterOneThatLasted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := &holds{hold: func(ctx context.Context, n int) error {
			if n%10 == 0 { // up for a while; the others fail
				time.Sleep(time.Hour)
			}
			return ErrUnreachable
		}}
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Hour)
		defer cancel()
		Keeper{Granted: func() []string { return []string{"x"} }, Hold: h.Hold}.Run(ctx)
		if d := h.at[10].Sub(h.at[9]) - time.Hour; d > 2*time.Second {
			t.Errorf("tried again after %s", d)
		}
		if d := h.at[9].Sub(h.at[8]); d < 12*time.Second {
			t.Errorf("after nine failures it waited only %s", d)
		}
	})
}

// A person who starts the computer they use looks for the other one at once.
func TestALinkIsBackWithin15SecondsWhenTheOtherWasOffForLessThanAnHour(t *testing.T) {
	for _, off := range []time.Duration{75 * time.Second, 50 * time.Minute} {
		synctest.Test(t, func(t *testing.T) {
			back := time.Now().Add(off)
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Hour)
			defer cancel()
			var after time.Duration
			Keeper{Granted: func() []string { return []string{"x"} }, Hold: func(context.Context, string) error {
				if after = time.Since(back); after >= 0 {
					cancel()
				}
				return ErrUnreachable
			}}.Run(ctx)
			if after < 0 || after > 15*time.Second {
				t.Errorf("off for %s: tried again %s after it was back", off, after)
			}
		})
	}
}

func TestTheKeeperFollowsThePermissionsAndTheNetwork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := &holds{hold: untilEnd}
		changed, network := make(chan struct{}), make(chan struct{})
		var mu sync.Mutex
		granted := []string{"x", "y"}
		set := func(g ...string) { mu.Lock(); granted = g; mu.Unlock() }
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			Keeper{Changed: changed, NetChanged: network, Hold: h.Hold,
				Granted: func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(granted) }}.Run(ctx)
		}()
		want := func(dials int, open string) {
			t.Helper()
			synctest.Wait()
			if d, o := h.state(); d != dials || o != open {
				t.Fatalf("%d links opened, now %s; want %d, %s", d, o, dials, open)
			}
		}
		want(2, "[x y]")
		set("y", "z")
		changed <- struct{}{}
		want(3, "[y z]")
		set("z") // its date passed, which gives no signal
		time.Sleep(keepLook)
		want(3, "[z]")
		network <- struct{}{}
		want(4, "[z]")
		cancel()
		<-done
		want(4, "[]")
	})
}
