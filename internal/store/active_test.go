package store

import (
	"context"
	"testing"
	"time"
)

// A database at schema version 15 holds an agent with no last-active time;
// opening it adds the column with the agent unset, and a call that names
// the agent then records one (D77).
func TestDatabaseAtVersionFifteenUpgradesWithLastActiveUnset(t *testing.T) {
	path := t.TempDir() + "/a2p2.db"
	saved := migrations
	migrations = saved[:15]
	s, err := Open(path)
	migrations = saved
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO agents (id, label, harness, cwd, first_seen_at, last_seen_at) VALUES ('w@1', 'w', 'h', '/w', 1000, 2000)`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	as, err := s.Agents(ctx)
	if err != nil || len(as) != 1 || !as[0].LastActive.IsZero() || as[0].LastSeen.UnixMilli() != 2000 {
		t.Fatalf("after the upgrade: %+v %v", as, err)
	}
	now := time.Now()
	if err := s.MarkActive(ctx, "w@1", now, time.Minute); err != nil {
		t.Fatal(err)
	}
	if as, _ = s.Agents(ctx); as[0].LastActive.UnixMilli() != now.UnixMilli() {
		t.Fatalf("not recorded: %+v", as[0])
	}
}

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
		v, err := s.TouchAgent(ctx, a, at)
		if err != nil {
			t.Fatal(err)
		}
		return v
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
}
