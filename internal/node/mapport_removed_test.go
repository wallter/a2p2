package node

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// D88: a decision with port mapping that 0.6 or earlier recorded (role
// "map_port", with or without "map_port_v2") loads as a plain on, keeps
// the IPv4-only scope of a role without "ipv6", and says that nothing is
// mapped; a decision taken now records no mapping and clears the notice.
func TestAStoredMapPortDecisionLoadsAsPlainOn(t *testing.T) {
	clock := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	a := newLNode(t, "a", &clock)
	ctx := context.Background()
	for _, role := range []string{"ipv6 map_port map_port_v2", "ipv6 map_port", "map_port"} {
		clock = clock.Add(time.Second)
		old := store.Request{ID: "old-" + strings.ReplaceAll(role, " ", "-"), Kind: store.RequestNetwork, Action: NetworkOn,
			Name: "0.0.0.0:7423", Role: role, Created: clock, DecidedAt: clock}
		if err := a.st.RecordDecision(ctx, old); err != nil {
			t.Fatal(err)
		}
		n, err := LoadNetwork(ctx, a.st)
		v4 := !strings.Contains(role, "ipv6")
		if err != nil || n.State != NetworkOn || n.Listen != "0.0.0.0:7423" || !n.MapPortRemoved || n.IPv4Only != v4 {
			t.Fatalf("%q: loaded %+v %v", role, n, err)
		}
		if strings.Contains(NetworkText(n), "router") {
			t.Fatalf("%q: the decision's text still offers mapping: %s", role, NetworkText(n))
		}
		s, err := OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: "a", Network: n})
		if err != nil {
			t.Fatal(err)
		}
		if nc, err := s.NetCheck(ctx); err != nil || !nc.MapPortRemoved || nc.IPv4Only != v4 {
			t.Fatalf("%q: net check %+v %v", role, nc, err)
		}
	}
	s, err := OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(time.Second)
	got, err := s.SetNetwork(ctx, Network{State: NetworkOn, Listen: "0.0.0.0:7423"}, "")
	if err != nil || got.MapPortRemoved {
		t.Fatalf("decided again: %+v %v", got, err)
	}
	q, ok, err := a.st.LatestDecision(ctx, store.RequestNetwork)
	if err != nil || !ok || q.Role != "ipv6" {
		t.Fatalf("recorded role %q %v", q.Role, err)
	}
	if n, _ := LoadNetwork(ctx, a.st); n.MapPortRemoved || n.IPv4Only {
		t.Fatalf("after a new decision: %+v", n)
	}
	if !strings.Contains(MapPortRemovedText, "recipes/overlay-network.md") || !strings.Contains(MapPortRemovedText, "Hub deployment") {
		t.Fatal("the notice does not point to a hub and an overlay network")
	}
}
