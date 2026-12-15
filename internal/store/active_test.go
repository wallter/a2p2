package store

import (
	"context"
	"testing"
	"time"
)

// Registering never moves last-active backward and rewrites it only when it
// is older than the interval; it returns the stored value.
func TestRegistrationKeepsALaterLastActiveAndReturnsTheStoredOne(t *testing.T) {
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
	if v := got(t0); !v.Equal(t0) {
		t.Fatalf("insert: %v", v)
	}
	if v := got(t0.Add(10 * time.Second)); !v.Equal(t0) {
		t.Fatalf("a registration inside the interval moved it: %v", v)
	}
	if v := got(t0.Add(-time.Hour)); !v.Equal(t0) {
		t.Fatalf("an older registration moved it backward: %v", v)
	}
	if v := got(t0.Add(2 * time.Minute)); !v.Equal(t0.Add(2 * time.Minute)) {
		t.Fatalf("after the interval: %v", v)
	}
	// A call that names the agent records its last-active time (D77), once
	// per interval; an unknown id changes nothing.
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
