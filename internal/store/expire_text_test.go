package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

func putUndecided(t *testing.T, s *Store, r *core.VerifiedRecord, now time.Time) {
	t.Helper()
	o, err := s.PutRecord(context.Background(), r, PutOpts{Now: now, MayRead: true, Undecided: true})
	if err != nil {
		t.Fatal(err)
	}
	wantOutcome(t, o, OutcomeStored)
}

func TestPruningWithMoreUndecidedPairsThanSQLiteTakesVariablesStillExpiresText(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	ctx := context.Background()
	a, b, c := testKey("a"), testKey("b"), testKey("c")
	kept := mk(t, a, core.RecordFields{})
	putUndecided(t, s, kept, t0)
	other := mk(t, b, core.RecordFields{})
	putUndecided(t, s, other, t0)
	live := mk(t, c, core.RecordFields{})
	wantOutcome(t, put(t, s, live, t0), OutcomeStored)

	keep := map[[2]string]bool{{testRoom, nodeOf(a)}: true}
	for i := range 40000 {
		keep[[2]string{testRoom, fmt.Sprintf("%064x", i)}] = true
	}
	n, err := s.ExpireText(ctx, t0.Add(Retention+time.Hour), func(*Reader) (map[[2]string]bool, error) { return keep, nil })
	if err != nil {
		t.Fatalf("prune with %d undecided pairs: %v", len(keep), err)
	}
	if n != 2 {
		t.Fatalf("prune changed %d records, want 2", n)
	}
	wantReason(t, s, kept.ID(), ReasonMissing)
	wantReason(t, s, other.ID(), ReasonExpired)
	wantReason(t, s, live.ID(), ReasonExpired)

	// The undecided text is still past retention, and nothing changes any more.
	changes := s.Changes()
	if n, err := s.ExpireText(ctx, t0.Add(Retention+2*time.Hour), func(*Reader) (map[[2]string]bool, error) { return keep, nil }); err != nil || n != 0 {
		t.Fatalf("prune with only undecided text left: %d changed, %v", n, err)
	}
	if s.Changes() != changes {
		t.Fatal("a prune that changed nothing signalled a change")
	}
}

func TestPruningWithFewOrNoUndecidedPairsExpiresOnlyTextPastRetention(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	ctx := context.Background()
	a, b := testKey("a"), testKey("b")
	old := mk(t, a, core.RecordFields{})
	putUndecided(t, s, old, t0)
	young := mk(t, b, core.RecordFields{Created: t0.Add(10 * 24 * time.Hour)})
	putUndecided(t, s, young, t0.Add(10*24*time.Hour))
	now := t0.Add(Retention + time.Hour)
	n, err := s.ExpireText(ctx, now, func(*Reader) (map[[2]string]bool, error) {
		return map[[2]string]bool{{testRoom, "someone else"}: true}, nil
	})
	if err != nil || n != 1 {
		t.Fatalf("prune: %d changed, %v; want 1", n, err)
	}
	wantReason(t, s, old.ID(), ReasonExpired)
	wantReason(t, s, young.ID(), ReasonMissing)
	if n, err := s.ExpireText(ctx, now.Add(10*24*time.Hour), nil); err != nil || n != 1 {
		t.Fatalf("second prune: %d changed, %v; want 1", n, err)
	}
	wantReason(t, s, young.ID(), ReasonExpired)
}
