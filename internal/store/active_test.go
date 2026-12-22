package store

import (
	"context"
	"testing"
	"time"
)

func TestRegistrationKeepsALaterLastActiveAndReturnsTheStoredOne(t *testing.T) {
	t.Parallel()
	s, err := Open(t.TempDir() + "/a2p2.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	t0 := time.Now().Truncate(time.Millisecond)
	a := Agent{ID: "x@1", Label: "x"}
	got := func(at time.Time) time.Time {
		v, _, err := s.RegisterWith(ctx, "n", a, at, false, nil)
		if err != nil {
			t.Fatal(err)
		}
		return v.LastActive
	}
	for _, at := range []time.Time{t0, t0.Add(time.Hour)} {
		if v := got(at); !v.IsZero() {
			t.Fatalf("a registration set it: %v", v)
		}
	}
	// As an earlier version left a registration.
	if _, err := s.db.Exec(`UPDATE agents SET last_active_at = last_seen_at`); err != nil {
		t.Fatal(err)
	}
	if v := got(t0); !v.IsZero() {
		t.Fatalf("the registration of an earlier version counts: %v", v)
	}
	// A call in the millisecond of the registration still counts.
	if err := s.MarkActive(ctx, "x@1", t0, time.Minute); err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Time{t0, t0.Add(2 * time.Minute), t0.Add(-time.Hour)} {
		if v := got(at); !v.Equal(t0.Add(time.Millisecond)) {
			t.Fatalf("a registration moved it: %v", v)
		}
	}

	later := t0.Add(10 * time.Minute)
	if err := s.MarkActive(ctx, "x@1", later, time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkActive(ctx, "nobody@1", later, time.Minute); err != nil {
		t.Fatal(err)
	}
	as, err := s.Agents(ctx)
	if err != nil || len(as) != 1 || !as[0].LastActive.Equal(later) {
		t.Fatalf("after MarkActive: %+v %v", as, err)
	}
}
