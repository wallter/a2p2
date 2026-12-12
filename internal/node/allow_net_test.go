package node

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Networking turned on under a permission that ends unused goes back to
// off, not while a join under it waits, and not once the person decided
// about networking; used, it stays on.
func TestAllowNetworkingGoesBackToOffWhenUnused(t *testing.T) {
	ctx := context.Background()
	netOf := func(a *allowSide) string {
		n, err := LoadNetwork(ctx, a.st)
		if err != nil {
			a.t.Fatal(err)
		}
		return n.State
	}
	clock, _, a, b, room := allowPair(t)
	pa, _ := ready(t, a, b, room)
	if _, err := a.s.AllowedNet(ctx, "x", Network{}); err != nil || netOf(a) != NetworkOn {
		t.Fatalf("networking on already: %v", err)
	}
	_, err := a.s.AllowedNet(ctx, "x", Network{State: NetworkOn, Listen: "0.0.0.0:9"})
	wantRefusal(t, "on already, at another port", err, ErrorNotAllowed, whyNetTerms)
	*clock = clock.Add(3 * 24 * time.Hour)
	a.settle()
	b.settle()
	if netOf(a) != NetworkOff || netOf(b) != NetworkOff {
		t.Fatalf("after the end: %s, %s", netOf(a), netOf(b))
	}
	if got := a.text(pa.ID); !strings.Contains(got, "off again") || !strings.Contains(got, "not used") {
		t.Fatalf("record:\n%s", got)
	}
	a.surface()
	a.give(AllowAsk{Room: room})
	_, err = a.s.AllowedNet(ctx, "x", Network{State: NetworkOn, Listen: "0.0.0.0:9"})
	wantRefusal(t, "another port", err, ErrorNotAllowed, whyNetTerms)
	a.netOn()
	if _, err := a.s.SetNetwork(ctx, Network{State: NetworkOn, Listen: "0.0.0.0:7423"}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.StopAllow(ctx, ""); err != nil || netOf(a) != NetworkOn {
		t.Fatalf("the person's own decision was undone: %v", err)
	}
	if _, err := a.s.SetNetwork(ctx, Network{State: NetworkOff}, ""); err != nil {
		t.Fatal(err)
	}
	a.surface()
	a.give(AllowAsk{Room: room})
	if _, err := a.s.SetNetwork(ctx, Network{State: NetworkOff}, ""); err != nil {
		t.Fatal(err)
	}
	_, err = a.s.AllowedNet(ctx, "x", Network{})
	wantRefusal(t, "after the person's net off", err, ErrorNoPermission, "a person must allow this")
}

// A second permission keeps the networking the first turned on: it stays
// while the second is open, for its own invite, stays once that was used,
// and goes back to off when neither was.
func TestAllowNetworkingStaysWhileAnotherPermissionIsOpen(t *testing.T) {
	ctx := context.Background()
	for _, used := range []bool{true, false} {
		clock, _, a, b, room := allowPair(t)
		a.give(AllowAsk{Room: room})
		b.give(AllowAsk{Join: true, Machines: []string{a.id}})
		a.netOn()
		b.netOn()
		a.give(AllowAsk{Room: room, Machines: []string{b.id}}) // replaces the first, unused
		a.settle()
		if n, _ := LoadNetwork(ctx, a.st); n.State != NetworkOn {
			t.Fatal("networking was turned off under an open permission")
		}
		want := NetworkOff
		if used {
			want = NetworkOn
			if o, err := b.allowedJoin(a.allowedInvite(room)); err != nil || o.State != JoinStateSigned {
				t.Fatalf("join: %+v %v", o, err)
			}
		}
		*clock = clock.Add(2 * time.Hour)
		a.settle()
		if n, _ := LoadNetwork(ctx, a.st); n.State != want {
			t.Fatalf("used %v: networking is %s", used, n.State)
		}
	}
}
