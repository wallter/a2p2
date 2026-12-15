package node

import (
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
