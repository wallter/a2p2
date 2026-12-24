package node

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/wallter/a2p2/internal/core"
)

func TestAPeerGetsOnlyItsShareOfTheHelpers(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := &verifyHelpers{most: 5, each: 3}
		hold, running := make(chan struct{}), map[string]*atomic.Int64{"a": {}, "b": {}}
		var wg sync.WaitGroup
		start := func(peer string, jobs int) {
			js := make([]func(), jobs)
			for i := range js {
				js[i] = func() { running[peer].Add(1); <-hold }
			}
			wg.Go(func() {
				if err := w.run(peer, js, func() error { return nil }); err != nil {
					t.Error(err)
				}
			})
			synctest.Wait()
		}
		start("a", 10)
		if n := running["a"].Load(); n != 4 { // three helpers and the caller
			t.Errorf("%d jobs of one peer at once, want 4", n)
		}
		start("a", 10) // another request of the same peer
		if n := running["a"].Load(); n != 5 {
			t.Errorf("%d jobs of one peer in two requests at once, want 5", n)
		}
		start("b", 10)
		if n := running["b"].Load(); n != 3 { // the two helpers left and the caller
			t.Errorf("%d jobs of another peer at once, want 3", n)
		}
		close(hold)
		wg.Wait()
		if w.busy != 0 || len(w.by) != 0 || running["a"].Load() != 20 || running["b"].Load() != 10 {
			t.Errorf("after all: %d busy, %v, %d and %d done", w.busy, w.by, running["a"].Load(), running["b"].Load())
		}
	})
}

func TestAnErrorEndsTheChecksAndWaitsForThoseStarted(t *testing.T) {
	t.Parallel()
	w := &verifyHelpers{most: 4, each: 4}
	var done atomic.Int64
	jobs := make([]func(), 9)
	for i := range jobs {
		jobs[i] = func() { done.Add(1) }
	}
	stop, left := errors.New("stop"), 3
	err := w.run("a", jobs, func() error {
		if left--; left < 0 {
			return stop
		}
		return nil
	})
	if !errors.Is(err, stop) || done.Load() != 3 || w.busy != 0 {
		t.Fatalf("%v after %d jobs, %d helpers still busy", err, done.Load(), w.busy)
	}
}

// Side by side or one by one, each record and entry has the same result in the
// same place.
func TestHelpersChangeNoResultOfACheck(t *testing.T) {
	t.Parallel()
	a, b, _, room, _, _ := pairWithClocks(t)
	heads, _ := a.r.rooms[room].logHeads()
	entry := a.r.rooms[room].ents[heads[0]].Wire()
	entries := []json.RawMessage{entry, flipSig(t, entry), json.RawMessage(`{}`), entry}
	var records []json.RawMessage
	for range 6 {
		b.send(room, "bob", "text")
	}
	for i, r := range b.records(room) {
		records = append(records, r.Wire())
		if i%2 == 0 {
			records = append(records, badRecord(t, r), json.RawMessage(`{}`))
		}
	}
	results := func(h *verifyHelpers) (out []bool) {
		a.x.helpers = h
		c, err := a.x.check(context.Background(), room, b.id, entries, func() []checkedRecord { return parseRecords(records) })
		if err != nil {
			t.Fatal(err)
		}
		keys, _, _ := a.r.checkKeys(room, parsedEntries(c.entries))
		for _, e := range c.entries {
			out = append(out, e.bad == nil && e.err == nil && e.v != nil)
		}
		for _, r := range c.records() {
			ok := false
			if r.rec != nil {
				var v *core.VerifiedRecord
				v, ok = r.verified(keys)
				ok = ok && v.ID() == r.rec.ID()
			}
			out = append(out, ok)
		}
		return out
	}
	alone, helped := results(&verifyHelpers{}), results(&verifyHelpers{most: 8, each: 8})
	good := 0
	for i := range alone {
		if alone[i] != helped[i] {
			t.Errorf("result %d: %v alone, %v with helpers", i, alone[i], helped[i])
		}
		if alone[i] {
			good++
		}
	}
	if good != 2+6 {
		t.Errorf("%d good of %v", good, alone)
	}
}
