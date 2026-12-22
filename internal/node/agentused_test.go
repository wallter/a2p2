package node

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestAnAgentThatUsedA2P2StaysAUserAcrossDaemonStarts(t *testing.T) {
	t.Parallel()
	var clock atomic.Int64
	clock.Store(time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC).UnixNano())
	pass := func(d time.Duration) { clock.Add(int64(d)) }
	s, st := openActiveSurface(t, func() time.Time { return time.Unix(0, clock.Load()).UTC() })
	defer st.Close()
	restart := func() {
		t.Helper()
		// The write is quick but not part of the call.
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
			s.act.mu.Lock()
			idle := !s.act.running
			s.act.mu.Unlock()
			if idle {
				break
			}
			if time.Now().After(end) {
				t.Fatal("the mark was never written")
			}
		}
		s.Close()
		n, err := OpenSurface(t.Context(), s.m, s.r, SurfaceOpts{Name: "box"})
		if err != nil {
			t.Fatal(err)
		}
		s = n
	}
	register := func(label string) string {
		t.Helper()
		a, err := s.Register(t.Context(), "claude", label, "/work/"+label)
		if err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	user := register("user")
	register("bystander")
	s.MarkActive(user) // in the same millisecond, well within the minute
	check := func(why string, want bool) {
		t.Helper()
		if got := s.UsesA2P2(t.Context(), "user"); got != want {
			t.Fatalf("%s: %v", why, got)
		}
		if s.UsesA2P2(t.Context(), "bystander") {
			t.Fatal(why, "an agent that only registered counts as a user")
		}
	}
	restart()
	check("after a restart", true)
	for _, d := range []time.Duration{time.Second, time.Hour} {
		pass(d)
		register("user")
		register("bystander")
		restart()
		register("user")
		restart()
		check("after new sessions registered", true)
	}
	restart()
	pass(IdleAfter + time.Second)
	check("long unused", false)
	register("user")
	restart()
	check("only registered since", false)
	s.Close()
}
