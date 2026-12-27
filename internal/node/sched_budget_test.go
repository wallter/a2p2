package node

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/wire"
)

func TestRoomsSharingAPeerShareItsBudget(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		net.oneWay = 5 * time.Millisecond
		a, b := newSNode(t, "a", net), newSNode(t, "b", net)
		var rooms []string
		for range 4 {
			rooms = append(rooms, sgroup(t, a, b))
		}
		schedule(t, net, a, b)
		net.run(t, time.Minute)
		start := net.clock.Now()
		ps := map[string][]pending{}
		var worst time.Duration
		for net.clock.Now().Sub(start) < time.Minute {
			for _, r := range rooms {
				ps[r] = append(ps[r], pending{a.send(r, "many rooms"), net.clock.Now()})
			}
			net.run(t, 200*time.Millisecond)
			for _, r := range rooms {
				ps[r], worst = arrived(t, net, b, r, ps[r], 2*time.Second, worst)
			}
		}
		ab, _ := requests(net.sent(), a.id, b.id, start, start.Add(time.Minute))
		t.Logf("worst delay %v; requests a to b in the minute %d", worst, ab)
		if ab > budgetCeiling {
			t.Fatalf("%d requests in a minute, budget %d", ab, budgetCeiling)
		}
	})
}

func TestRoomsStartingTogetherKeepFewerRequestsInFlightThanTheListenerAllows(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		net.oneWay = 20 * time.Millisecond
		a, b := newSNode(t, "a", net), newSNode(t, "b", net)
		var rooms []string
		for range 8 {
			rooms = append(rooms, sgroup(t, a, b))
		}
		schedule(t, net, a, b)
		net.run(t, time.Minute)
		start := net.clock.Now()
		ps := map[string][]pending{}
		var worst time.Duration
		for net.clock.Now().Sub(start) < 10*time.Second {
			for _, r := range rooms {
				ps[r] = append(ps[r], pending{a.send(r, "together"), net.clock.Now()})
			}
			net.run(t, 50*time.Millisecond)
			for _, r := range rooms {
				// Up to about 2 s by the random waits of eight rooms that write 160 messages a second.
				ps[r], worst = arrived(t, net, b, r, ps[r], 3*time.Second, worst)
			}
		}
		net.mu.Lock()
		peak := net.peak[[2]string{a.id, b.id}]
		net.mu.Unlock()
		t.Logf("most requests in flight from a to b at once: %d; worst delay %v", peak, worst)
		if peak > PullBudgetSlots || peak >= 4 {
			t.Fatalf("%d requests in flight to one peer, at most %d (the listener allows 4)", peak, PullBudgetSlots)
		}
	})
}

func TestABacklogLargerThanOneExchangeArrivesWithNoLaterWrite(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		net.oneWay = 5 * time.Millisecond
		a, b := newSNode(t, "a", net), newSNode(t, "b", net)
		b.x.offerLimit = 2
		room := sgroup(t, a, b)
		net.memNet.mu.Lock()
		net.noInbound[b.id] = true
		net.memNet.mu.Unlock()
		schedule(t, net, a, b)
		net.run(t, time.Minute)
		start := net.clock.Now()
		var ids []string
		for range 300 {
			ids = append(ids, b.send(room, "backlog"))
		}
		for _, id := range ids {
			awaitAt(t, net, a, room, id, start, time.Minute, "a record of the backlog")
		}
		reqs, offers := requests(net.sent(), b.id, a.id, start, net.clock.Now())
		t.Logf("all at a after %v, %d requests, %d with offers", net.clock.Now().Sub(start), reqs, offers)
		if offers <= pullMaxRequests {
			t.Fatalf("%d requests with offers: the backlog fitted in one exchange, the test shows nothing", offers)
		}
	})
}

func TestTheNextExchangeTakesDetailFromWhereACappedOneStopped(t *testing.T) {
	t.Parallel()
	x := &Exchange{resume: map[[2]string]string{}}
	differ := []string{"a1", "b2", "c3", "d4"}
	check := func(what string, d []string, from, before []string) {
		t.Helper()
		f, b := x.resumed("r", "p", d)
		if !slices.Equal(f, from) || !slices.Equal(b, before) {
			t.Fatalf("%s: %v then %v, want %v then %v", what, f, b, from, before)
		}
	}
	check("with nothing to resume", differ, differ, nil)
	x.setResume("r", "p", "c3")
	check("resumed", differ, []string{"c3", "d4"}, []string{"a1", "b2"})
	check("resumed past an author no longer differing", []string{"a1", "d4"}, []string{"d4"}, []string{"a1"})
	if f, b := x.resumed("r", "q", differ); !slices.Equal(f, differ) || b != nil {
		t.Fatalf("another peer: %v %v", f, b)
	}
	x.setResume("r", "p", "")
	check("after a round that ended", differ, differ, nil)
}

func TestAStarOfFourOutboundOnlySpokesDeliversEverythingWithinTheBudget(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		net.oneWay = 5 * time.Millisecond
		hub := newSNode(t, "hub", net)
		var spokes []*snode
		for i := range 4 {
			spokes = append(spokes, newSNode(t, fmt.Sprintf("s%d", i), net))
		}
		room := sgroup(t, hub, spokes...)
		net.memNet.mu.Lock()
		for _, s := range spokes {
			net.noInbound[s.id] = true
		}
		net.memNet.mu.Unlock()
		schedule(t, net, append([]*snode{hub}, spokes...)...)
		net.run(t, time.Minute)
		type sentTo struct {
			p  pending
			to *snode
		}
		var ps []sentTo
		start := net.clock.Now()
		worst := time.Duration(0)
		check := func() {
			now := net.clock.Now()
			rest := ps[:0]
			for _, x := range ps {
				took := now.Sub(x.p.at)
				if x.to.holds(room, x.p.id) {
					worst = max(worst, took)
					continue
				}
				if took > 5*time.Second {
					t.Fatalf("a message sent at %v not at %s after %v", x.p.at.Sub(start), x.to.name, took)
				}
				rest = append(rest, x)
			}
			ps = rest
		}
		step := 125 * time.Millisecond
		for i := 0; net.clock.Now().Sub(start) < time.Minute; i++ {
			w := spokes[i%len(spokes)]
			id := w.send(room, "spoke")
			for _, r := range spokes {
				if r != w {
					ps = append(ps, sentTo{pending{id, net.clock.Now()}, r})
				}
			}
			for range 5 {
				net.run(t, step/5)
				check()
			}
		}
		for len(ps) > 0 {
			net.run(t, 10*time.Millisecond)
			check()
		}
		for _, s := range spokes {
			n, offers := requests(net.sent(), s.id, hub.id, start, start.Add(time.Minute))
			t.Logf("%s: %d requests to the hub in the minute (%d with offers)", s.name, n, offers)
			if n > budgetCeiling {
				t.Fatalf("%s sent the hub %d requests in a minute, ceiling %d", s.name, n, budgetCeiling)
			}
		}
		t.Logf("worst spoke-to-spoke delay %v", worst)
	})
}

func TestARestartStartsTheBudgetFull(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		a := newSNode(t, "a", net)
		ctx := context.Background()
		admitAll := func(x *Exchange) (at time.Duration) {
			start := time.Now()
			for range int(PullBudgetBurst) {
				tk, err := x.budget.admit(ctx, "peer", nil)
				if err != nil {
					t.Fatal(err)
				}
				tk.done()
			}
			return time.Since(start)
		}
		admitAll(a.x)
		took := admitAll(a.x)
		if took < time.Duration(PullBudgetBurst-1)*tokenGap {
			t.Fatalf("a spent bucket admitted its burst again in %v", took)
		}
		restarted := NewExchange(a.r, net.link(a.id), ExchangeOpts{After: net.clock.After})
		if took := admitAll(restarted); took != 0 {
			t.Fatalf("after a restart the burst took %v, want at once", took)
		}
	})
}

func TestAPeerThatClaimsToHoldNothingAfterEveryOfferIsBackedOffAfterOneWrite(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		net.oneWay = 5 * time.Millisecond
		b, a := newSNode(t, "b", net), newSNode(t, "a", net)
		b.x.offerLimit = 1
		room := sgroup(t, b, a)
		for range 80 {
			b.send(room, "history")
		}
		k := 0
		net.memNet.mu.Lock()
		net.tamper = func(from, to string, resp *wire.PullResponse) {
			if from != b.id || to != a.id {
				return
			}
			if resp.Detail != nil {
				resp.Detail = map[string][]wire.StreamDetail{b.id: {}}
				resp.Page, resp.More = nil, false
				return
			}
			k++
			sum := sha512.Sum384(fmt.Appendf(nil, "digest %d", k))
			resp.Same, resp.Authors = false, []string{b.id}
			resp.Digests = map[string]string{b.id: hex.EncodeToString(sum[:])}
			resp.Sum = wire.Sum(resp.Digests)
		}
		net.memNet.mu.Unlock()
		schedule(t, net, a, b)
		net.run(t, 2*time.Minute)
		b.send(room, "one write")
		start := net.clock.Now()
		var per, offers []int
		for i := range 5 {
			net.run(t, time.Minute)
			n, o := requests(net.sent(), b.id, a.id, start.Add(time.Duration(i)*time.Minute), start.Add(time.Duration(i+1)*time.Minute))
			per, offers = append(per, n), append(offers, o)
		}
		t.Logf("requests to the peer in each minute after the write: %v (with offers %v)", per, offers)
		if offers[0] < pullMaxRequests {
			t.Fatalf("%d offers after the write: no exchange reached the cap, the test shows nothing", offers[0])
		}
		if per[0] > 150 {
			t.Fatalf("%d requests in the first minute after one write, at most 150", per[0])
		}
		if rest := per[1] + per[2] + per[3] + per[4]; rest > 50 {
			t.Fatalf("%d requests in minutes 2 to 5 after one write, at most 50: not backed off (%v)", rest, per)
		}
	})
}
