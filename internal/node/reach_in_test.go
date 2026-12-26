package node

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

func TestAMemberThatConnectedInRecentlyMakesReachYesUntilTheWindowPassesOrItIsRemoved(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	members := []string{"m1"}
	r := NewReacher(&fakeDialBack{}, ReachOpts{Now: func() time.Time { return now },
		Members: func() []string { mu.Lock(); defer mu.Unlock(); return members },
		Addrs:   func() []string { return []string{"127.0.0.1:17423"} }})
	r.ConnectedIn("stranger", "127.0.0.1:17423")
	if got := r.Get(); got.State != ReachUnknown || len(got.ConnectedIn) != 0 {
		t.Fatalf("a non-member's connection counted: %+v", got)
	}
	r.ConnectedIn("m1", "127.0.0.1:17423")
	now = now.Add(12 * time.Second)
	got := r.Get()
	if got.State != ReachYes || len(got.ConnectedIn) != 1 || got.ConnectedIn[0].AgoS != 12 ||
		got.ConnectedIn[0].Local != "127.0.0.1:17423" || !strings.Contains(got.Why, "connected in 12 s ago") ||
		!strings.Contains(got.Why, "does not test the other addresses") {
		t.Fatalf("after a member connected in: %+v", got)
	}
	now = now.Add(InboundFor)
	if got := r.Get(); got.State != ReachUnknown || len(got.ConnectedIn) != 0 {
		t.Fatalf("after the window: %+v", got)
	}
	r.ConnectedIn("m1", "127.0.0.1:17423")
	mu.Lock()
	members = nil
	mu.Unlock()
	if got := r.Get(); got.State != ReachUnknown || len(got.ConnectedIn) != 0 {
		t.Fatalf("a removed member's connection counted: %+v", got)
	}
}

func TestNetCheckCountsAMemberThatConnectsInAndBlamesTheNetworkOnlyWhenAKnownAddressFailed(t *testing.T) {
	t.Parallel()
	ci := &ConnectIn{Node: "m1", AgoS: 12}
	nc := NetCheck{State: NetworkOn, Listening: true, Listen: "127.0.0.1:17423",
		Members: []MemberCheck{{RoomLabel: "demo", Node: "m1", ConnectsIn: ci}},
		Reach:   Reach{State: ReachYes, ConnectedIn: []ConnectIn{*ci}}}
	if got := Advice(nc); got != "1 of 1 members connects in to this machine; nothing to do." {
		t.Fatalf("advice %q", got)
	}
	nc.Members[0].ConnectsIn = nil
	if got := Advice(nc); strings.Contains(got, "lets connections out") {
		t.Fatalf("no address known, none connected in: %q", got)
	}
	nc.Members[0].Addrs = []wire.AddrCheck{{Addr: "192.0.2.7:7423", Result: wire.ProbeTimeout}}
	if got := Advice(nc); !strings.Contains(got, "lets connections out") {
		t.Fatalf("a known address failed: %q", got)
	}
}

func TestStatusAndNetCheckShowTheSameConnectedInState(t *testing.T) {
	t.Parallel()
	clock := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	a := newLNode(t, "a", &clock)
	r := NewReacher(&fakeDialBack{}, ReachOpts{Members: func() []string { return []string{"m1"} },
		Now: func() time.Time { return clock }, Addrs: func() []string { return []string{"127.0.0.1:17423"} }})
	s, err := OpenSurface(context.Background(), a.m, a.r, SurfaceOpts{Name: "a", Reach: r,
		Network: Network{State: NetworkOn, Listen: "127.0.0.1:17423"}})
	if err != nil {
		t.Fatal(err)
	}
	r.ConnectedIn("m1", "127.0.0.1:17423")
	if got := s.ReachNow(); got.State != ReachYes || len(got.ConnectedIn) != 1 {
		t.Fatalf("status %+v", got)
	}
	nc, err := s.NetCheck(context.Background())
	if err != nil || nc.Reach.State != ReachYes || len(nc.Reach.ConnectedIn) != 1 {
		t.Fatalf("net check %+v %v", nc.Reach, err)
	}
}

func TestInboundHistoryStaysBoundedWhenTheClockStallsOrStepsBack(t *testing.T) {
	t.Parallel()
	now := time.Unix(100, 0)
	r := NewReacher(&fakeDialBack{}, ReachOpts{Now: func() time.Time { return now }})
	for i := range maxInbound {
		r.ConnectedIn(fmt.Sprint(i), "first")
	}
	for _, node := range []string{"same-time", "earlier"} {
		r.ConnectedIn(node, "initial")
		r.ConnectedIn(node, "updated")
		if len(r.in) != maxInbound || r.in[node].local != "updated" {
			t.Fatalf("after %s: %d connections, latest %+v", node, len(r.in), r.in[node])
		}
		now = now.Add(-time.Minute)
	}
	now = now.Add(time.Hour)
	r.ConnectedIn("latest", "local")
	if _, ok := r.in["earlier"]; ok {
		t.Fatal("the oldest connection was not evicted")
	}
}

func TestInboundStatusCountsSharedMembersOnceAndOrdersTiesByID(t *testing.T) {
	t.Parallel()
	a, b, c, _, _ := dialBackRoom(t)
	other := a.create("other")
	for _, peer := range []*lnode{b, c} {
		a.change(other, Change{Kind: core.EntryAdd, Target: peer.id, Name: "member", History: true})
	}
	ids := []string{b.id, c.id}
	slices.Sort(ids)
	r := NewReacher(&fakeDialBack{}, ReachOpts{Members: a.r.OtherMembers, Now: func() time.Time { return *a.clock }})
	for _, id := range []string{ids[1], a.id, ids[0]} {
		r.ConnectedIn(id, "local")
	}
	for range 5 {
		got := r.Get().ConnectedIn
		if len(got) != 2 || got[0].Node != ids[0] || got[1].Node != ids[1] {
			t.Fatalf("got %+v, want %v", got, ids)
		}
	}
}

func TestClockStepBackDoesNotMakeAFutureConnectionCount(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	r := NewReacher(&fakeDialBack{}, ReachOpts{Now: func() time.Time { return now },
		Members: func() []string { return []string{"m1"} },
		Addrs:   func() []string { return []string{"127.0.0.1:17423"} }})
	r.ConnectedIn("m1", "127.0.0.1:17423")
	now = now.Add(-time.Hour)
	got := r.Get()
	if got.State != ReachUnknown || len(got.ConnectedIn) != 0 {
		t.Fatalf("a connection dated after now counts: %+v", got)
	}
	if strings.Contains(got.Why, "-") {
		t.Fatalf("why %q shows a negative time", got.Why)
	}
}
