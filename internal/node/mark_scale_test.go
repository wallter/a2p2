package node

import (
	"maps"
	"strconv"
	"sync"
	"testing"
)

// A broadcast reaches distinct watchers. A fast adapter accepts before
// the next report, a slow adapter after every watcher has a token.
// Requirements: A1
func TestBroadcastReportsSurvive1400Watchers(t *testing.T) {
	for _, timing := range []string{"immediate", "delayed"} {
		t.Run(timing, func(t *testing.T) {
			delay := timing == "delayed"
			s := newSurf(t).s
			const count = 1400
			type watcher struct{ agent, key, token string }
			all := make([]watcher, count)
			items := []waitItem{{Key: "broadcast", Version: "original"}}
			rejected, repeated := 0, 0
			commit := func(w watcher) {
				ok, err := s.CommitMark(w.agent, w.token)
				if err != nil {
					t.Fatal(err)
				}
				if !ok {
					rejected++
				}
			}
			for i := range all {
				label := "agent-" + strconv.Itoa(i)
				key := reportedKey(label, "local", inboxFilter{})
				report := s.reported.current(key).freshOf(items)
				token := s.prepare(label, key, items, report, true)
				all[i] = watcher{label + "@" + s.m.ID, key, token}
				if !delay {
					commit(all[i])
				}
			}
			if delay {
				for _, w := range all {
					commit(w)
				}
			}
			for _, w := range all {
				if s.reported.current(w.key).freshOf(items).count != 0 {
					repeated++
				}
			}
			if rejected != 0 || repeated != 0 {
				t.Fatalf("%d watchers: %d unconfirmed tokens, %d repeated reports", count, rejected, repeated)
			}
		})
	}
}

// BenchmarkWaitMarkFanout measures just the report cache, once per
// watcher. Each round replaces every watcher's committed version.
func BenchmarkWaitMarkFanout(b *testing.B) {
	for _, n := range []int{14, 100, 1400} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			s := newSurf(b).s
			labels := make([]string, n)
			keys := make([]string, n)
			agents := make([]string, n)
			for i := range n {
				labels[i] = "agent-" + strconv.Itoa(i)
				keys[i] = reportedKey(labels[i], "local", inboxFilter{})
				agents[i] = labels[i] + "@" + s.m.ID
			}
			i := 0
			b.ReportAllocs()
			for b.Loop() {
				j := i % n
				items := []waitItem{{Key: "broadcast", Version: strconv.Itoa(i / n)}}
				r := s.reported.current(keys[j]).freshOf(items)
				token := s.prepare(labels[j], keys[j], items, r, true)
				if ok, err := s.CommitMark(agents[j], token); err != nil || !ok {
					b.Fatal("report rejected", err)
				}
				i++
			}
		})
	}
}

// Requirements: A1
func TestWaitMarkIDCountTracksReplacementStaleCommitsAndEviction(t *testing.T) {
	s := newSurf(t).s
	agent := "bob@" + s.m.ID
	check := func() {
		t.Helper()
		r := &s.reported
		total := 0
		for _, m := range r.m {
			total += len(m.order)
		}
		for _, p := range r.pending {
			total += len(p.set.order)
		}
		if total != r.ids || total > MaxReportedTotal || len(r.m) > MaxReportedMarks || len(r.pending) > MaxPendingMarks {
			t.Fatalf("counted %d, retained %d across %d committed and %d pending", r.ids, total, len(r.m), len(r.pending))
		}
	}
	prepare := func(key string, n int) string {
		items := make([]waitItem, n)
		for i := range items {
			items[i] = waitItem{Key: strconv.Itoa(i), Version: "1"}
		}
		return s.prepare("bob", key, items, s.reported.current(key).freshOf(items), true)
	}
	commit := func(token string, want bool) {
		t.Helper()
		if ok, err := s.CommitMark(agent, token); ok != want || err != nil {
			t.Fatalf("commit: %v %v, want %v", ok, err, want)
		}
		check()
	}
	first := prepare("k", 1)
	stale := prepare("k", 2)
	check()
	commit(first, true)
	commit(first, true)
	commit(stale, false)
	commit(prepare("k", 3), true)
	oldest := prepare("oldest", 1)
	for i := range MaxPendingMarks {
		prepare("pending"+strconv.Itoa(i), 1)
	}
	check()
	commit(oldest, false)
	for i := range MaxReportedTotal/MaxReportedKeys + 2 {
		commit(prepare("large"+strconv.Itoa(i), MaxReportedKeys), true)
	}

	// Fill the committed cache from independent waits. Once every
	// large set is evicted, each remaining mark must hold one ID.
	var wg sync.WaitGroup
	for worker := range 16 {
		wg.Go(func() {
			for i := worker; i < MaxReportedMarks+1; i += 16 {
				token := prepare("worker"+strconv.Itoa(i), 1)
				if ok, err := s.CommitMark(agent, token); err != nil || !ok {
					t.Errorf("concurrent commit: %v %v", ok, err)
					return
				}
			}
		})
	}
	wg.Wait()
	check()
	if len(s.reported.m) != MaxReportedMarks || s.reported.ids != MaxReportedMarks {
		t.Fatalf("got %d committed marks and %d IDs", len(s.reported.m), s.reported.ids)
	}
}

// BenchmarkWaitMarkPressure times only the eviction work under the lock.
// One new report arrives at a full cache. The oldest 1,400 reports each
// hold one ID. Newer backlogs fill the remaining budget.
func BenchmarkWaitMarkPressure(b *testing.B) {
	const small = 1400
	ids := make([]reportedKV, MaxReportedKeys)
	base := make(map[string]*reportedSet)
	for i, left := 0, MaxReportedTotal; left > 0; i++ {
		n := 1
		if i >= small {
			n = min(left, len(ids))
		}
		base[strconv.Itoa(i)] = &reportedSet{at: uint64(i + 1), order: ids[:n]}
		left -= n
	}
	for _, burst := range []int{1, 2, 16, small} {
		b.Run(strconv.Itoa(burst), func(b *testing.B) {
			pending := pendingMark{at: uint64(len(base) + 1), set: &reportedSet{order: ids[:burst]}}
			r := reportedMarks{pending: map[string]pendingMark{"new": pending}}
			b.ReportAllocs()
			for b.Loop() {
				b.StopTimer()
				r.m = maps.Clone(base)
				r.ids = MaxReportedTotal + burst
				b.StartTimer()
				r.trim("")
				if r.ids != MaxReportedTotal || len(r.m) != len(base)-burst {
					b.Fatal("wrong eviction count")
				}
			}
		})
	}
}

// Requirements: A1
func TestBulkEvictionPreservesBaseAndOrdersPendingWithCommitted(t *testing.T) {
	old := MaxReportedTotal
	MaxReportedTotal = 8
	t.Cleanup(func() { MaxReportedTotal = old })
	s := newSurf(t).s
	agent := "bob@" + s.m.ID
	prepare := func(key string, n int) string {
		items := make([]waitItem, n)
		for i := range items {
			items[i] = waitItem{Key: strconv.Itoa(i), Version: "1"}
		}
		return s.prepare("bob", key, items, s.reported.current(key).freshOf(items), true)
	}
	commit := func(token string) {
		t.Helper()
		if ok, err := s.CommitMark(agent, token); err != nil || !ok {
			t.Fatalf("commit: %v %v", ok, err)
		}
	}
	commit(prepare("base", 1))
	for i := range 3 {
		commit(prepare("early"+strconv.Itoa(i), 1))
	}
	oldest := prepare("old pending", 1)
	commit(prepare("old committed", 1))
	second := prepare("second pending", 1)
	newest := prepare("new pending", 1)
	next := prepare("base", 6)
	r := &s.reported
	if r.m["base"] == nil || r.pending[newest].set == nil {
		t.Fatal("lost the protected mark or newest pending report")
	}
	if r.ids != 8 || len(r.m) != 1 || r.pending[oldest].set != nil || r.pending[second].set != nil || r.m["old committed"] != nil {
		t.Fatal("expected the oldest eligible pending and committed reports to leave together")
	}
	commit(next)
	commit(newest)
	if r.ids != 7 {
		t.Fatalf("retained %d IDs after replacement, want 7", r.ids)
	}

	// With this artificially small budget, even the base and its
	// replacement alone cannot coexist. Keep the committed base.
	commit(prepare("base", 1))
	for i := range 5 {
		prepare("extra"+strconv.Itoa(i), 1)
	}
	base := r.m["base"]
	oversized := prepare("base", 8)
	if r.m["base"] != base || r.ids != 1 || len(r.pending) != 0 || len(r.m) != 1 {
		t.Fatal("expected only the protected mark after exhausting all eligible reports")
	}
	if ok, err := s.CommitMark(agent, oversized); err != nil || ok {
		t.Fatalf("evicted replacement commit: %v %v", ok, err)
	}
}
