package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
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

// TestARegistrationRacingAReservationIsRefusedInItsTransaction: the
// register check is made again in TouchAgent's own transaction, so a
// reservation made just before it is never bypassed, and harness relay
// never registers a label not reserved.
func TestARegistrationRacingAReservationIsRefusedInItsTransaction(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	var taken *ErrRelayTaken
	if _, err := s.TouchAgent(ctx, Agent{ID: "slack@x", Label: "slack", Harness: RelayHarness}, t0); !errors.As(err, &taken) {
		t.Fatalf("relay for a label not reserved: %v", err)
	}
	if _, _, err := s.AddRelay(ctx, "slack", RelayHarness, t0); err != nil {
		t.Fatal(err)
	}
	for _, a := range []Agent{{ID: "slack@x", Label: "slack", Harness: "cli"}, {ID: "Slack@x", Label: "Slack", Harness: RelayHarness}} {
		if _, err := s.TouchAgent(ctx, a, t0); !errors.As(err, &taken) {
			t.Fatalf("%+v after the reservation: %v", a, err)
		}
	}
	if _, err := s.TouchAgent(ctx, Agent{ID: "slack@x", Label: "slack", Harness: RelayHarness}, t0); err != nil {
		t.Fatalf("the relay: %v", err)
	}
	if as, err := s.Agents(ctx); err != nil || len(as) != 1 || as[0].Harness != RelayHarness {
		t.Fatalf("agents %+v %v", as, err)
	}
}

// TestARelayMarkIsDecidedInThePublishingTransaction: a record is marked
// only when, in the transaction that stores it, its label is reserved and
// its agent is registered as the relay; the mark stays with the record
// after the reservation is removed, and a record written then is not
// marked.
func TestARelayMarkIsDecidedInThePublishingTransaction(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	if _, _, err := s.AddRelay(ctx, "slack", RelayHarness, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TouchAgent(ctx, Agent{ID: "slack@x", Label: "slack", Harness: RelayHarness}, t0); err != nil {
		t.Fatal(err)
	}
	write := func(key string) string {
		t.Helper()
		r := mk(t, testKey(key), core.RecordFields{Agent: "slack"})
		if _, err := s.Write(ctx, t0, func(*Reader) (*core.VerifiedRecord, error) { return r, nil }); err != nil {
			t.Fatal(err)
		}
		return r.ID()
	}
	before := write("a")
	if _, err := s.RemoveRelay(ctx, "slack"); err != nil {
		t.Fatal(err)
	}
	after := write("b")
	b, a := RoomRecord{testRoom, before}, RoomRecord{testRoom, after}
	m, err := s.RelayMarks(ctx, []RoomRecord{b, a})
	if err != nil || m[b] != "slack" || m[a] != "" {
		t.Fatalf("marks %v %v", m, err)
	}
}

// TestAnAgentRegisteredAsRelayBeforeD95CannotBecomeTheRelay: before
// migration 20 any harness name was accepted, relay included. The step
// renames such rows, so their label counts as an ordinary agent's and
// cannot be reserved: that agent's session would write as the relay.
func TestAnAgentRegisteredAsRelayBeforeD95CannotBecomeTheRelay(t *testing.T) {
	ctx := context.Background()
	s, path := openTest(t)
	// Back to schema 19, with a pre-D95 agent of harness relay.
	for _, q := range append(slices.Clone(backToSchema20), `DROP TABLE relays`, `DROP TABLE relay_marks`,
		`INSERT INTO agents (id, label, harness, cwd, first_seen_at, last_seen_at, last_active_at) VALUES ('slack@x', 'slack', 'relay', '', 0, 0, 0)`,
		`PRAGMA user_version = 19`) {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	s.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	as, err := s.Agents(ctx)
	if err != nil || len(as) != 1 || as[0].Harness == RelayHarness {
		t.Fatalf("agents after the step: %+v %v", as, err)
	}
	var taken *ErrRelayTaken
	if _, _, err := s.AddRelay(ctx, "slack", RelayHarness, t0); !errors.As(err, &taken) || taken.Harness == "" {
		t.Fatalf("reserving the old agent's label: %v", err)
	}
}
