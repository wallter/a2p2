package node

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/wire"
)

func TestAllowNetworkingGoesBackToOffWhenUnused(t *testing.T) {
	t.Parallel()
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
	if _, err := a.s.SetNetwork(ctx, Network{State: NetworkOn, Listen: "0.0.0.0:7423"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.StopAllow(ctx, ""); err != nil || netOf(a) != NetworkOn {
		t.Fatalf("the person's own decision was undone: %v", err)
	}
	if _, err := a.s.SetNetwork(ctx, Network{State: NetworkOff}); err != nil {
		t.Fatal(err)
	}
	a.surface()
	a.give(AllowAsk{Room: room})
	if _, err := a.s.SetNetwork(ctx, Network{State: NetworkOff}); err != nil {
		t.Fatal(err)
	}
	_, err = a.s.AllowedNet(ctx, "x", Network{})
	wantRefusal(t, "after the person's net off", err, ErrorNoPermission, "a person must allow this")
}

func TestAllowNetworkingStaysWhileAnotherPermissionIsOpen(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, used := range []bool{true, false} {
		clock, _, a, b, room := allowPair(t)
		a.give(AllowAsk{Room: room})
		b.give(AllowAsk{Join: true, Machines: []string{a.id}})
		a.netOn()
		b.netOn()
		a.give(AllowAsk{Room: room, Machines: []string{b.id}})
		a.settle()
		if n, _ := LoadNetwork(ctx, a.st); n.State != NetworkOn {
			t.Fatal("networking was turned off under an open permission")
		}
		want := NetworkOff
		if used {
			want = NetworkOn
			if o, err := b.allowedJoin(a.allowedInvite(room)); err != nil || o.State != wire.JoinStateSigned {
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

func TestAllowNetUsesThePermissionForTheAddressAskedFor(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, _, a, _, room := allowPair(t)
	room2 := a.create("ops")
	p1 := a.give(AllowAsk{Room: room, Listen: "0.0.0.0:7424"})
	p2 := a.give(AllowAsk{Room: room2, Listen: "0.0.0.0:7423"})
	got, err := a.s.AllowedNet(ctx, "x", Network{State: NetworkOn, Listen: "0.0.0.0:7424"})
	if err != nil {
		t.Fatalf("AllowedNet(7424): %v", err)
	}
	if got.State != NetworkOn || got.Listen != "0.0.0.0:7424" {
		t.Fatalf("got = %+v, want on at 0.0.0.0:7424", got)
	}
	if text := a.text(p1.ID); !strings.Contains(text, "turned networking on") {
		t.Fatalf("matching older permission was not recorded as used:\n%s", text)
	}
	if text := a.text(p2.ID); strings.Contains(text, "turned networking on") {
		t.Fatalf("newer non-matching permission should remain unused:\n%s", text)
	}
	_, err = a.s.AllowedNet(ctx, "x", Network{State: NetworkOn, Listen: "0.0.0.0:9"})
	wantRefusal(t, "unpermitted address while on", err, ErrorNotAllowed, whyNetTerms)
}
