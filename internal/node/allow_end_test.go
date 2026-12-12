package node

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// Test 4 of the review. Whatever falls between the accept and the signing,
// nothing is signed that the permission does not cover at that moment, the
// place stays free, and the join waits for the person.
func TestAllowWhatEndsThePermissionBeforeSigning(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		do   func(a *allowSide, clock *time.Time)
		why  string
	}{
		{"its time passes", func(_ *allowSide, c *time.Time) { *c = c.Add(time.Minute) }, store.EndedTime},
		{"the clock is set back", func(_ *allowSide, c *time.Time) { *c = c.Add(-time.Hour) }, store.EndedClock},
		{"a person stops it", func(a *allowSide, _ *time.Time) {
			if _, err := a.s.StopAllow(ctx, ""); err != nil {
				a.t.Fatal(err)
			}
		}, store.EndedStopped},
		{"a person turns networking off", func(a *allowSide, _ *time.Time) {
			if _, err := a.s.SetNetwork(ctx, Network{State: NetworkOff}, ""); err != nil {
				a.t.Fatal(err)
			}
		}, store.EndedNetOff},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clock, _, a, b, room := allowPair(t)
			pa := a.give(AllowAsk{Room: room, Lasts: time.Hour})
			b.give(AllowAsk{Join: true, Machines: []string{a.id}, Lasts: 24 * time.Hour})
			a.netOn()
			b.netOn()
			*clock = clock.Add(55 * time.Minute)
			a.settle() // a minute's tick: the latest time is noted
			tok := a.allowedInvite(room)
			*clock = clock.Add(4*time.Minute + 30*time.Second)
			hook(t, "allow:sign", func() error { tc.do(a, clock); return nil })
			if o, err := b.s.AllowedJoin(ctx, "b", tok, 0); err != nil || o.State != JoinStateAccepted && o.State != JoinStateExpired {
				t.Fatalf("join: %+v %v", o, err)
			}
			testHook = nil
			a.settle()
			wantUsed(t, a, pa.ID, 0, tc.why)
			wantNodes(t, "members", a.state(room).Members, a.id)
			if len(a.r.rooms[room].ents) != 1 {
				t.Fatal("an entry was stored")
			}
		})
	}
}

// A crash between the accept and the approval leaves the join waiting; the
// next start decides it again, and uses one place.
func TestAllowCrashBetweenAcceptAndSigningIsDecidedAtStart(t *testing.T) {
	_, _, a, b, room := allowPair(t)
	pa, pb := ready(t, a, b, room)
	tok := a.allowedInvite(room)
	hook(t, "allow:sign", func() error { return errors.New("crash") })
	if o, err := b.s.AllowedJoin(context.Background(), "b", tok, 0); err != nil || o.State != JoinStateAccepted {
		t.Fatalf("join: %+v %v", o, err)
	}
	wantUsed(t, a, pa.ID, 0, "")
	// While it waits, its place has an open invite: no second one is made,
	// and b accepts no other.
	_, err := a.s.AllowedInvite(context.Background(), "x", room)
	wantRefusal(t, "a second invite", err, ErrorNotAllowed, whyInviteOpen)
	testHook = nil
	a.again()
	wantUsed(t, a, pa.ID, 1, store.EndedUsed)
	if o, err := b.allowedJoin(tok); err != nil || o.State != JoinStateSigned {
		t.Fatalf("after the restart: %+v %v", o, err)
	}
	wantUsed(t, b, pb.ID, 1, store.EndedUsed)
	a.again()
	wantUsed(t, a, pa.ID, 1, store.EndedUsed)
	_, err = a.s.AllowedInvite(context.Background(), "x", room)
	wantRefusal(t, "an invite once used up", err, ErrorNoPermission, "a person must allow this")
}

// The count and the end hold across a restart and a clock moved either
// way: an invite made before the restart is refused after the end.
func TestAllowEndHoldsAcrossARestartAndAClockChange(t *testing.T) {
	for _, move := range []time.Duration{73 * time.Hour, -24 * time.Hour} {
		clock, _, a, b, room := allowPair(t)
		pa, _ := ready(t, a, b, room)
		tok := a.allowedInvite(room)
		start := *clock
		*clock = clock.Add(move)
		a.again()
		*clock = start // the clock put right again does not open it again
		a.again()
		if x := a.record(pa.ID); x.Open() {
			t.Fatalf("moved %v: still open", move)
		}
		if o, err := b.allowedJoin(tok); err == nil && o.State == JoinStateSigned {
			t.Fatalf("moved %v: joined", move)
		}
		wantNodes(t, "members", a.state(room).Members, a.id)
	}
}
