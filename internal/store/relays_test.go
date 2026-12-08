package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestARelayReservationSurvivesARestartWithItsTime (D95): a reservation
// is one row of relays, kept across a reopen with its first time; a label
// differing only in case, or one an agent registered with another
// harness, is refused in the same transaction.
func TestARelayReservationSurvivesARestartWithItsTime(t *testing.T) {
	ctx := context.Background()
	s, path := openTest(t)
	r, added, err := s.AddRelay(ctx, "slack", "relay", t0)
	if err != nil || !added || r.Label != "slack" || !r.Added.Equal(t0) {
		t.Fatalf("add: %+v %v %v", r, added, err)
	}
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if r, added, err := s.AddRelay(ctx, "slack", "relay", t0.Add(time.Hour)); err != nil || added || !r.Added.Equal(t0) {
		t.Fatalf("again after a reopen: %+v %v %v", r, added, err)
	}
	var taken *ErrRelayTaken
	if _, _, err := s.AddRelay(ctx, "Slack", "relay", t0); !errors.As(err, &taken) || taken.Other != "slack" {
		t.Fatalf("a case variant: %v", err)
	}
	if _, err := s.TouchAgent(ctx, Agent{ID: "Teams@x", Label: "Teams", Harness: "claude"}, t0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AddRelay(ctx, "teams", "relay", t0); !errors.As(err, &taken) || taken.Harness != "claude" {
		t.Fatalf("a label an agent registered: %v", err)
	}
	if rs, err := s.Relays(ctx); err != nil || len(rs) != 1 || rs[0].Label != "slack" || !rs[0].Added.Equal(t0) {
		t.Fatalf("relays %+v %v", rs, err)
	}
}
