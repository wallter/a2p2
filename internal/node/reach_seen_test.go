package node

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

type liar struct {
	mu    sync.Mutex
	saw   string
	asked [][]string
	open  map[string]bool
}

func (l *liar) DialBack(_ context.Context, _ string, addrs []string) (*wire.DialBackResponse, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.asked = append(l.asked, slices.Clone(addrs))
	r := &wire.DialBackResponse{V: wire.PullVersion, Saw: l.saw}
	for _, a := range addrs {
		if l.open == nil || l.open[a] {
			r.Reached = append(r.Reached, a)
		}
	}
	return r, nil
}

func TestWhatAMemberSaysItSawIsShownAndNeverAdvertised(t *testing.T) {
	t.Parallel()
	l := &liar{saw: "198.51.100.66"}
	r := NewReacher(l, ReachOpts{Members: func() []string { return []string{"p"} },
		Addrs: func() []string { return []string{"192.168.1.5:7423"} }})
	for range 3 {
		r.Check(context.Background(), []string{"p"}, true)
	}
	got := r.Get()
	for _, a := range l.asked {
		if !slices.Equal(a, []string{"192.168.1.5:7423"}) {
			t.Fatalf("asked about %v", a)
		}
	}
	if !slices.Equal(got.Saw, []string{"198.51.100.66"}) || got.State != ReachYes {
		t.Fatalf("reach %+v", got)
	}
}

func TestReachIsUnknownWhenTheMembersThatAnsweredTriedNothing(t *testing.T) {
	t.Parallel()
	f := &fakeDialBack{resp: map[string]*wire.DialBackResponse{"p": {V: wire.PullVersion, NotTried: []string{"192.168.1.5:7423"}}}}
	r := NewReacher(f, ReachOpts{Members: func() []string { return []string{"p"} },
		Addrs: func() []string { return []string{"192.168.1.5:7423"} }})
	got := r.Check(context.Background(), []string{"p"}, true)
	if got.State != ReachUnknown || !strings.Contains(got.Why, NotTriedText) || !slices.Equal(got.NotTried, []string{"192.168.1.5:7423"}) {
		t.Fatalf("%+v", got)
	}
}

func TestANetworkingDecisionFromBeforeIPv6StaysIPv4OnlyUntilDecidedAgain(t *testing.T) {
	t.Parallel()
	clock := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	a := newLNode(t, "a", &clock)
	old := store.Request{ID: "old-decision", Kind: store.RequestNetwork, Action: NetworkOn, Name: "0.0.0.0:7423",
		Created: clock, DecidedAt: clock}
	if err := a.st.RecordDecision(context.Background(), old); err != nil {
		t.Fatal(err)
	}
	n, err := LoadNetwork(context.Background(), a.st)
	if err != nil || !n.IPv4Only || !strings.Contains(NetworkText(n), "IPv4 only") {
		t.Fatalf("old decision %+v %v: %s", n, err, NetworkText(n))
	}
	s, err := OpenSurface(context.Background(), a.m, a.r, SurfaceOpts{Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(time.Second)
	if _, err := s.SetNetwork(context.Background(), Network{State: NetworkOn, Listen: "0.0.0.0:7423"}); err != nil {
		t.Fatal(err)
	}
	n, _ = LoadNetwork(context.Background(), a.st)
	if n.IPv4Only || !strings.Contains(NetworkText(n), "IPv4 and IPv6") {
		t.Fatalf("new decision %+v: %s", n, NetworkText(n))
	}
}

func TestNetCheckGivesTheAdvertiseLineForAPortForwardedByHand(t *testing.T) {
	t.Parallel()
	nc := NetCheck{State: NetworkOn, Listening: true, Listen: "0.0.0.0:7423", Advertised: []string{"192.168.1.5:7423"},
		Members: []MemberCheck{{RoomLabel: "team", Node: "n", Reached: true}},
		Reach:   Reach{State: ReachNo, Saw: []string{"192.168.1.9", "203.0.113.9"}}}
	nc.Forward = forwardLine(nc)
	if nc.Forward != `"advertise": ["203.0.113.9:7423", "192.168.1.5:7423"]` {
		t.Fatalf("forward %q", nc.Forward)
	}
	if got := Advice(nc); !strings.Contains(got, nc.Forward) {
		t.Fatalf("advice %q", got)
	}
	nc.Reach.Saw = []string{"100.64.3.2"}
	if got := forwardLine(nc); got != "" {
		t.Fatalf("forward behind CGNAT %q", got)
	}
}
