package node

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func openActiveSurface(t *testing.T, nowFn func() time.Time) (*Surface, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "a2p2.db"))
	if err != nil {
		t.Fatal(err)
	}
	key, err := core.GenerateKey()
	if err != nil {
		st.Close()
		t.Fatal(err)
	}
	m := NewMachine(st, key, MachineOpts{Now: nowFn})
	ctx := context.Background()
	rooms, err := OpenRooms(ctx, m)
	if err != nil {
		st.Close()
		t.Fatal(err)
	}
	s, err := OpenSurface(ctx, m, rooms, SurfaceOpts{Name: "box"})
	if err != nil {
		st.Close()
		t.Fatal(err)
	}
	return s, st
}

func TestMarkActiveCoalescesConcurrentAgents(t *testing.T) {
	t.Parallel()
	var clock atomic.Int64
	t0 := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	clock.Store(t0.UnixNano())
	s, st := openActiveSurface(t, func() time.Time { return time.Unix(0, clock.Load()).UTC() })
	defer st.Close()
	defer s.Close()

	ctx := context.Background()
	const n = 16
	ids := make([]string, n)
	for i := range n {
		a, err := s.Register(ctx, "cli", fmt.Sprintf("worker-%02d", i), "")
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = a.ID
	}

	later := t0.Add(2 * store.ActiveEvery)
	clock.Store(later.UnixNano())

	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func(agent string) {
			defer wg.Done()
			<-start
			for range 4 {
				s.MarkActive(agent)
			}
		}(id)
	}
	close(start)
	wg.Wait()

	deadline := time.Now().Add(5 * time.Second)
	for {
		agents, err := s.Agents(ctx)
		if err != nil {
			t.Fatal(err)
		}
		byID := make(map[string]time.Time, len(agents))
		for _, a := range agents {
			byID[a.ID] = a.LastActive
		}
		missing := 0
		for _, id := range ids {
			if !byID[id].Equal(later) {
				missing++
			}
		}
		if missing == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d of %d concurrent MarkActive updates were dropped", missing, n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestMarkActiveDrainsCleanlyOnCloseBeforeStoreClose(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("waits for in-flight write", func(t *testing.T) {
		var clock atomic.Int64
		t0 := time.Date(2026, 12, 21, 11, 0, 0, 0, time.UTC)
		clock.Store(t0.UnixNano())
		s, st := openActiveSurface(t, func() time.Time { return time.Unix(0, clock.Load()).UTC() })
		a, err := s.Register(ctx, "cli", "slow-worker", "")
		if err != nil {
			st.Close()
			t.Fatal(err)
		}

		entered := make(chan struct{}, 1)
		release := make(chan struct{})
		var storeClosed atomic.Bool
		var postClose atomic.Int32
		s.act.beforeWrite = func() {
			if storeClosed.Load() {
				postClose.Add(1)
			}
			select {
			case entered <- struct{}{}:
			default:
			}
			<-release
		}

		clock.Store(t0.Add(2 * store.ActiveEvery).UnixNano())
		s.MarkActive(a.ID)
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			close(release)
			s.Close()
			st.Close()
			t.Fatal("MarkActive worker did not start")
		}

		closed := make(chan struct{})
		go func() {
			s.Close()
			close(closed)
		}()

		select {
		case <-closed:
			close(release)
			st.Close()
			t.Fatal("Surface.Close returned while MarkActive write was still in flight")
		case <-time.After(30 * time.Millisecond):
		}

		close(release)
		select {
		case <-closed:
		case <-time.After(5 * time.Second):
			st.Close()
			t.Fatal("Surface.Close did not finish after write unblocked")
		}

		storeClosed.Store(true)
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		s.MarkActive(a.ID)
		s.Close()
		if postClose.Load() != 0 {
			t.Fatalf("observed %d MarkActive DB writes after store close", postClose.Load())
		}
	})

	t.Run("concurrent hammering during close", func(t *testing.T) {
		for iter := range 12 {
			var clock atomic.Int64
			t0 := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
			clock.Store(t0.UnixNano())
			s, st := openActiveSurface(t, func() time.Time { return time.Unix(0, clock.Load()).UTC() })

			ids := make([]string, 8)
			for i := range ids {
				a, err := s.Register(ctx, "cli", fmt.Sprintf("agent-%d-%d", iter, i), "")
				if err != nil {
					s.Close()
					st.Close()
					t.Fatal(err)
				}
				ids[i] = a.ID
			}

			var storeClosed atomic.Bool
			var postClose atomic.Int32
			s.act.beforeWrite = func() {
				if storeClosed.Load() {
					postClose.Add(1)
				}
			}

			clock.Store(t0.Add(2 * store.ActiveEvery).UnixNano())

			stop := make(chan struct{})
			var wg sync.WaitGroup
			for i := range 16 {
				wg.Add(1)
				go func(idx int) {
					defer wg.Done()
					id := ids[idx%len(ids)]
					for {
						s.MarkActive(id)
						select {
						case <-stop:
							return
						default:
						}
					}
				}(i)
			}

			time.Sleep(5 * time.Millisecond)
			s.Close()
			storeClosed.Store(true)
			if err := st.Close(); err != nil {
				close(stop)
				wg.Wait()
				t.Fatalf("iter %d: store close: %v", iter, err)
			}
			close(stop)
			wg.Wait()

			if postClose.Load() != 0 {
				t.Fatalf("iter %d: observed %d MarkActive DB writes after store close", iter, postClose.Load())
			}
		}
	})
}

func TestMarkActiveRechecksThrottleForQueuedDuplicate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var clock atomic.Int64
	t0 := time.Date(2026, 12, 21, 13, 0, 0, 0, time.UTC)
	clock.Store(t0.UnixNano())
	s, st := openActiveSurface(t, func() time.Time { return time.Unix(0, clock.Load()).UTC() })
	defer st.Close()
	defer s.Close()

	a, err := s.Register(ctx, "cli", "dup-worker", "")
	if err != nil {
		t.Fatal(err)
	}

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var writes atomic.Int32
	s.act.beforeWrite = func() {
		if writes.Add(1) == 1 {
			entered <- struct{}{}
			<-release
		}
	}

	t1 := t0.Add(2 * store.ActiveEvery)
	clock.Store(t1.UnixNano())
	s.MarkActive(a.ID)

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("first MarkActive write did not start")
	}

	t2 := t1.Add(store.ActiveEvery / 2)
	clock.Store(t2.UnixNano())
	s.MarkActive(a.ID)

	close(release)

	deadline := time.Now().Add(5 * time.Second)
	for {
		s.act.mu.Lock()
		idle := !s.act.running && len(s.act.pending) == 0
		s.act.mu.Unlock()
		if idle {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("drainActive did not become idle")
		}
		time.Sleep(5 * time.Millisecond)
	}

	if got := writes.Load(); got != 1 {
		t.Fatalf("DB writes after queued duplicate within throttle window = %d, want 1", got)
	}

	t3 := t1.Add(store.ActiveEvery + time.Second)
	clock.Store(t3.UnixNano())
	s.MarkActive(a.ID)

	deadline = time.Now().Add(5 * time.Second)
	for {
		agents, err := s.Agents(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, ag := range agents {
			if ag.ID == a.ID && ag.LastActive.Equal(t3) {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("stored LastActive did not advance to %v after throttle window from first write", t3)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
