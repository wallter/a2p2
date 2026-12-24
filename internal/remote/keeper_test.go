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
		err  error
		most int
	}{{ErrUnreachable, 90}, {ErrTooOld, 20}, {ErrBusy, 20}} {
		synctest.Test(t, func(t *testing.T) {
			h := &holds{hold: func(context.Context, int) error { return c.err }}
			ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
			defer cancel()
			Keeper{Granted: func() []string { return []string{"x"} }, Hold: h.Hold}.Run(ctx)
			if n, _ := h.state(); n < 7 || n > c.most {
				t.Errorf("%v: asked %d times in an hour", c.err, n)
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
		if d := h.at[9].Sub(h.at[8]); d < 40*time.Second {
			t.Errorf("after nine failures it waited only %s", d)
		}
	})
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
