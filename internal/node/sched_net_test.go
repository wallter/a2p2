package node

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/wire"
)

func scheduleOne(t *testing.T, net *recNet, n *snode) *Scheduler {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s := NewScheduler(n.x, SchedOpts{Now: net.clock.Now, After: net.clock.After, Jitter: func() float64 { return 0.5 }})
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	return s
}

func setDown(net *recNet, id string, v bool) {
	net.memNet.mu.Lock()
	net.down[id] = v
	net.memNet.mu.Unlock()
}

func toPeer(log []sent, to string) []sent {
	var out []sent
	for _, s := range log {
		if s.to == to {
			out = append(out, s)
		}
	}
	return out
}

func TestANetworkChangeEndsATransportBackOffAndThePeerIsDialledWithinSeconds(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		a, b := newSNode(t, "a", net), newSNode(t, "b", net)
		sgroup(t, a, b)
		setDown(net, b.id, true)
		s := scheduleOne(t, net, a)
		net.run(t, 10*time.Minute)
		before := len(toPeer(net.sent(), b.id))
		setDown(net, b.id, false)
		at := net.clock.Now()
		s.NetChanged("network")
		net.run(t, 5*time.Second)
		log := toPeer(net.sent(), b.id)
		if len(log) <= before {
			t.Fatal("not dialled within 5 seconds of the network change")
		}
		if got := log[before].at.Sub(at); got >= 5*time.Second {
			t.Fatalf("dialled %v after the network change", got)
		}
	})
}

func TestARefusalBackOffSurvivesANetworkChange(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		err   error
		early bool
	}{
		"a transport failure is the control":  {errUnreachable, true},
		"an address this machine refuses":     {wire.ErrAddrRefused, false},
		"the budget for unverified addresses": {wire.ErrDialBudget, false},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				net := newRecNet()
				a, b := newSNode(t, "a", net), newSNode(t, "b", net)
				sgroup(t, a, b)
				net.refuse = func(string, string, *wire.PullRequest) error { return c.err }
				s := scheduleOne(t, net, a)
				net.run(t, 4*time.Second)
				s.NetChanged("network")
				net.run(t, 20*time.Second)
				log := toPeer(net.sent(), b.id)
				if len(log) < 4 {
					t.Fatalf("%d pulls", len(log))
				}
				gap := log[3].at.Sub(log[2].at)
				if c.early && gap >= 4*time.Second {
					t.Fatalf("the control was not shortened: %v", gap)
				}
				if !c.early && gap != 4*time.Second {
					t.Fatalf("the back-off was cut to %v", gap)
				}
			})
		})
	}
}

func TestARetryAfterBackOffSurvivesANetworkChange(t *testing.T) {
	t.Parallel()
	for name, status := range map[string]int{"429": 429, "503": 503} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				net := newRecNet()
				a, b := newSNode(t, "a", net), newSNode(t, "b", net)
				sgroup(t, a, b)
				busy := wire.Refuse(status, wire.CodeRateLimited, "")
				busy.RetryAfter = 120 * time.Second
				net.refuse = func(string, string, *wire.PullRequest) error { return busy }
				s := scheduleOne(t, net, a)
				net.run(t, 5*time.Second)
				s.NetChanged("network")
				net.run(t, 100*time.Second)
				if n := len(toPeer(net.sent(), b.id)); n != 1 {
					t.Fatalf("%d pulls before the Retry-After ended", n)
				}
				net.run(t, 30*time.Second)
				if n := len(toPeer(net.sent(), b.id)); n < 2 {
					t.Fatal("not tried again after the Retry-After")
				}
			})
		})
	}
}

func TestASpinBackOffSurvivesANetworkChange(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		a, b := newSNode(t, "a", net), newSNode(t, "b", net)
		room := sgroup(t, a, b)
		s := NewScheduler(a.x, SchedOpts{Now: net.clock.Now, After: net.clock.After, Jitter: func() float64 { return 0.5 }})
		s.failed(room, b.id, errUnreachable)
		for range 3 {
			s.spun(room, b.id, true, 0)
		}
		until := s.peers[[2]string{room, b.id}].until
		s.NetChanged("network")
		ps := s.peers[[2]string{room, b.id}]
		if !ps.until.Equal(until) || ps.spins != 3 {
			t.Fatalf("a network change moved a spin back-off from %v to %v", until, ps.until)
		}
	})
}

func TestTheSchedulerComparesBackOffDeadlinesByWallTime(t *testing.T) {
	t.Parallel()
	s := NewScheduler(&Exchange{}, SchedOpts{})
	if got := s.o.Now().String(); strings.Contains(got, "m=") {
		t.Fatalf("a deadline would carry a monotonic reading that stops during suspend: %s", got)
	}
}

func TestASuspendThatOutlastsABackOffCountsTowardItOnceTheSchedulerWakes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		a, b := newSNode(t, "a", net), newSNode(t, "b", net)
		sgroup(t, a, b)
		setDown(net, b.id, true)
		var skew atomic.Int64
		now := func() time.Time { return time.Now().Add(time.Duration(skew.Load())) }
		ctx, cancel := context.WithCancel(context.Background())
		s := NewScheduler(a.x, SchedOpts{Now: now, After: net.clock.After, Jitter: func() float64 { return 0.5 }})
		done := make(chan struct{})
		go func() { defer close(done); s.Run(ctx) }()
		t.Cleanup(func() { cancel(); <-done })
		net.run(t, 10*time.Minute)
		before := len(toPeer(net.sent(), b.id))
		setDown(net, b.id, false)
		skew.Add(int64(8 * time.Hour))
		s.NetChanged("wake")
		net.run(t, time.Second)
		if len(toPeer(net.sent(), b.id)) <= before {
			t.Fatal("a night asleep did not end the back-off")
		}
	})
}

func TestFlappingInterfacesDoNotDialMoreThanTheFloor(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		a, b := newSNode(t, "a", net), newSNode(t, "b", net)
		sgroup(t, a, b)
		setDown(net, b.id, true)
		s := scheduleOne(t, net, a)
		start := net.clock.Now()
		for range 200 {
			s.NetChanged("network")
			net.run(t, 300*time.Millisecond)
		}
		n := 0
		for _, p := range toPeer(net.sent(), b.id) {
			if p.at.Sub(start) <= 60*time.Second {
				n++
			}
		}
		if n > 12 {
			t.Fatalf("%d dials in 60 seconds of flapping, the floor and the ordinary back-off allow about 12", n)
		}
	})
}

func TestAContactAfterASilenceAllowsOneTryAndKeepsTheFailureCount(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		a, b, c := newSNode(t, "a", net), newSNode(t, "b", net), newSNode(t, "c", net)
		room := sgroup(t, a, b, c)
		s := NewScheduler(a.x, SchedOpts{Now: net.clock.Now, After: net.clock.After, Jitter: func() float64 { return 0.5 }})
		for range 8 {
			s.failed(room, b.id, errUnreachable)
			s.failed(room, c.id, errUnreachable)
		}
		cUntil := s.peers[[2]string{room, c.id}].until
		s.PeerContact(b.id)
		pb := s.peers[[2]string{room, b.id}]
		if pb.fails != 8 {
			t.Fatalf("contact lowered the failure count to %d", pb.fails)
		}
		if d := pb.until.Sub(net.clock.Now()); d > SchedBackoffMin {
			t.Fatalf("contact after a silence left the back-off at %v", d)
		}
		if !s.peers[[2]string{room, c.id}].until.Equal(cUntil) {
			t.Fatal("contact from one peer ended another's back-off")
		}
		s.failed(room, b.id, errUnreachable)
		until := pb.until
		time.Sleep(time.Minute)
		s.PeerContact(b.id)
		if !pb.until.Equal(until) {
			t.Fatal("a second contact within the silence ended the back-off again")
		}
		s.PeerReached(b.id)
		if pb.until.Equal(until) {
			t.Fatal("an address that answered a check left the back-off as it was")
		}
		time.Sleep(SchedBackoffMax + time.Second)
		s.failed(room, b.id, errUnreachable)
		until = pb.until
		s.PeerContact(b.id)
		if pb.until.Equal(until) || pb.fails != 10 {
			t.Fatalf("a contact after another silence did not allow a try: fails %d", pb.fails)
		}
	})
}

func TestAPeerThatKeepsContactingUsButCannotBeDialledIsDialledAtTheNormalBackOffRate(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		a, b := newSNode(t, "a", net), newSNode(t, "b", net)
		sgroup(t, a, b)
		setDown(net, b.id, true)
		s := scheduleOne(t, net, a)
		start := net.clock.Now()
		for range 13 {
			s.PeerContact(b.id)
			net.run(t, 10*time.Second)
		}
		n := 0
		for _, p := range toPeer(net.sent(), b.id) {
			if p.at.Sub(start) <= 130*time.Second {
				n++
			}
		}
		if n > 9 {
			t.Fatalf("%d dials in 130 seconds of contact from a peer, the ordinary back-off makes about 8", n)
		}
	})
}

func TestASignalInsideTheResetFloorIsDelayedNotDropped(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		a, b := newSNode(t, "a", net), newSNode(t, "b", net)
		room := sgroup(t, a, b)
		s := NewScheduler(a.x, SchedOpts{Now: net.clock.Now, After: net.clock.After, Jitter: func() float64 { return 0.5 }})
		fail := func() {
			for range 9 {
				s.failed(room, b.id, errUnreachable)
			}
		}
		fail()
		s.NetChanged("wake")
		fail()
		time.Sleep(5 * time.Second)
		s.NetChanged("network")
		if s.eligible(room) != nil {
			t.Fatal("the second signal inside the floor acted at once")
		}
		if _, idle := s.pick(room, slotStable); idle != NetResetFloor-5*time.Second {
			t.Fatalf("the scheduler would sleep %v, not until the floor ends", idle)
		}
		time.Sleep(NetResetFloor - 5*time.Second)
		s.eligible(room)
		time.Sleep(SchedBackoffMin)
		if got := s.eligible(room); len(got) != 1 {
			t.Fatalf("the delayed signal never acted: %v", got)
		}
	})
}

func TestADeadlineFarBeyondItsOwnBackOffIsTreatedAsExpiredWhenTheClockGoesBack(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		a, b := newSNode(t, "a", net), newSNode(t, "b", net)
		room := sgroup(t, a, b)
		var skew atomic.Int64
		now := func() time.Time { return time.Now().Add(time.Duration(skew.Load())) }
		s := NewScheduler(a.x, SchedOpts{Now: now, After: net.clock.After, Jitter: func() float64 { return 0.5 }})
		for range 9 {
			s.failed(room, b.id, errUnreachable)
		}
		if len(s.eligible(room)) != 0 {
			t.Fatal("not backed off")
		}
		skew.Store(int64(-time.Hour))
		if len(s.eligible(room)) != 1 {
			t.Fatal("a clock set back an hour froze the peer")
		}
		busy := wire.Refuse(429, wire.CodeRateLimited, "")
		busy.RetryAfter = time.Hour
		s.failed(room, b.id, busy)
		skew.Store(int64(-3 * time.Hour))
		if len(s.eligible(room)) != 1 {
			t.Fatal("a clock set back three hours froze the peer past its Retry-After")
		}
	})
}

func TestAFailedRedialAfterAResetBacksOffFromTwoSecondsNotFiveMinutes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		a, b := newSNode(t, "a", net), newSNode(t, "b", net)
		sgroup(t, a, b)
		setDown(net, b.id, true)
		s := scheduleOne(t, net, a)
		net.run(t, 10*time.Minute)
		before := len(toPeer(net.sent(), b.id))
		s.NetChanged("network")
		net.run(t, 30*time.Second)
		log := toPeer(net.sent(), b.id)[before:]
		if len(log) < 3 {
			t.Fatalf("%d dials after the reset", len(log))
		}
		if g := log[1].at.Sub(log[0].at); g != 2*time.Second {
			t.Fatalf("first gap after the reset %v, want 2s", g)
		}
		if g := log[2].at.Sub(log[1].at); g != 4*time.Second {
			t.Fatalf("second gap after the reset %v, want 4s", g)
		}
	})
}

type resetLink struct {
	wire.PullTransport
	n *atomic.Int32
}

func (l resetLink) ResetPeers() { l.n.Add(1) }

func TestANetworkChangeAsksTheTransportToDropItsIdleConnections(t *testing.T) {
	t.Parallel()
	net := newRecNet()
	a := newSNode(t, "a", net)
	var n atomic.Int32
	a.x.t = resetLink{net.link(a.id), &n}
	NewScheduler(a.x, SchedOpts{}).NetChanged("network")
	if n.Load() != 1 {
		t.Fatalf("%d resets", n.Load())
	}
}

func TestAnAuthenticatedPullFromAMemberReportsContactAndOneFromAStrangerDoesNot(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		a, b, c := newSNode(t, "a", net), newSNode(t, "b", net), newSNode(t, "c", net)
		room := sgroup(t, a, b)
		var got atomic.Value
		a.x.OnContact = func(p string) { got.Store(p) }
		_, _ = a.x.Serve(context.Background(), c.id, &wire.PullRequest{V: wire.PullVersion, Room: room})
		if got.Load() != nil {
			t.Fatalf("contact reported for a stranger: %v", got.Load())
		}
		scheduleOne(t, net, b)
		net.run(t, 2*time.Second)
		if got.Load() != b.id {
			t.Fatalf("contact %v, want the member", got.Load())
		}
	})
}

func TestANetCheckThatReachesAPeerEndsItsBackOffAndPromotesTheAddressThatWorked(t *testing.T) {
	t.Parallel()
	a, b, _, _, _ := dialBackRoom(t)
	book := addrbook.NewBook()
	book.Replace(b.id, []string{"198.51.100.20:7423", "198.51.100.2:7423"}, *a.clock)
	pr := fakeProber{b.id + " 198.51.100.2:7423": wire.ProbeReached, b.id + " 198.51.100.20:7423": wire.ProbeTimeout}
	var reached []string
	s, err := OpenSurface(context.Background(), a.m, a.r, SurfaceOpts{Name: "a", Book: book,
		Addrs: func() []string { return nil }, Network: Network{State: NetworkOutbound}, Probe: pr,
		OnReached: func(n string) { reached = append(reached, n) }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.NetCheck(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(reached) != 1 || reached[0] != b.id {
		t.Fatalf("reached %v", reached)
	}
	if got := book.Addrs(b.id); got[0] != "198.51.100.2:7423" {
		t.Fatalf("addresses %v: the one that worked is not first", got)
	}
}

func TestAFailureFromAPullStartedBeforeANetworkChangeBacksOffFromTheResetNotFromTheOldCount(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		a, b := newSNode(t, "a", net), newSNode(t, "b", net)
		room := sgroup(t, a, b)
		s := NewScheduler(a.x, SchedOpts{Now: net.clock.Now, After: net.clock.After, Jitter: func() float64 { return 0.5 }})
		for range 9 {
			s.failed(room, b.id, errUnreachable)
		}
		time.Sleep(SchedBackoffMax + time.Minute)
		started := s.generation()
		s.NetChanged("network")
		s.failedAt(room, b.id, errUnreachable, started)
		ps := s.peers[[2]string{room, b.id}]
		if d := ps.until.Sub(net.clock.Now()); ps.fails != 1 || d > SchedBackoffMin {
			t.Fatalf("a pull that began before the change failed after it: fails %d, back-off %v", ps.fails, d)
		}
		time.Sleep(time.Minute)
		s.failedAt(room, b.id, errUnreachable, s.generation())
		if ps.fails != 2 {
			t.Fatalf("a failure after the change did not count: %d", ps.fails)
		}
	})
}

func TestTheResetFloorIsPerMachineNotPerRoom(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		a, b := newSNode(t, "a", net), newSNode(t, "b", net)
		s := NewScheduler(a.x, SchedOpts{Now: net.clock.Now, After: net.clock.After, Jitter: func() float64 { return 0.5 }})
		fail := func(room string) {
			for range 9 {
				s.failed(room, b.id, errUnreachable)
			}
		}
		fail("r1")
		s.NetChanged("network")
		fail("r2")
		time.Sleep(5 * time.Second)
		s.NetChanged("network")
		if d := s.peers[[2]string{"r2", b.id}].until.Sub(net.clock.Now()); d < time.Minute {
			t.Fatalf("a second room got a reset inside the machine's floor: back-off %v", d)
		}
		time.Sleep(NetResetFloor + time.Second)
		fail("r1")
		fail("r2")
		s.NetChanged("network")
		for _, r := range []string{"r1", "r2"} {
			if d := s.peers[[2]string{r, b.id}].until.Sub(net.clock.Now()); d > SchedBackoffMin {
				t.Fatalf("%s was not reset together with the others: back-off %v", r, d)
			}
		}
	})
}

func TestAClockSetBackDoesNotHoldBackAResetOrAContact(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		a, b := newSNode(t, "a", net), newSNode(t, "b", net)
		var skew atomic.Int64
		now := func() time.Time { return time.Now().Add(time.Duration(skew.Load())) }
		s := NewScheduler(a.x, SchedOpts{Now: now, After: net.clock.After, Jitter: func() float64 { return 0.5 }})
		for range 3 {
			s.failed("r", b.id, errUnreachable)
		}
		s.NetChanged("network")
		s.PeerContact(b.id)
		skew.Store(int64(-time.Hour))
		for range 3 {
			s.failed("r", b.id, errUnreachable)
		}
		s.NetChanged("network")
		if d := s.peers[[2]string{"r", b.id}].until.Sub(now()); d > SchedBackoffMin {
			t.Fatalf("a reset floor measured across a backward step held the reset back: %v", d)
		}
		s.failed("r", b.id, errUnreachable)
		s.PeerContact(b.id)
		if d := s.peers[[2]string{"r", b.id}].until.Sub(now()); d > SchedBackoffMin {
			t.Fatalf("a contact silence measured across a backward step held the contact back: %v", d)
		}
	})
}

func TestTheContactAndResetRecordsExpireAndAreForgottenForMachinesThatLeft(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		a, b := newSNode(t, "a", net), newSNode(t, "b", net)
		room := sgroup(t, a, b)
		s := NewScheduler(a.x, SchedOpts{Now: net.clock.Now, After: net.clock.After, Jitter: func() float64 { return 0.5 }})
		s.failed(room, b.id, errUnreachable)
		s.NetChanged("network")
		s.PeerContact(b.id)
		s.PeerContact("gone")
		s.prune([]string{b.id})
		if _, ok := s.contact["gone"]; ok || len(s.contact) != 1 || len(s.resets) != 1 {
			t.Fatalf("after a machine left: %v %v", s.contact, s.resets)
		}
		time.Sleep(SchedBackoffMax + time.Second)
		s.eligible(room)
		if len(s.contact) != 0 || len(s.resets) != 0 {
			t.Fatalf("records outlived their windows: %v %v", s.contact, s.resets)
		}
	})
}

func TestANetCheckThatReachesAPeerBringsItsNextPullForwardAndKeepsTheFailureCount(t *testing.T) {
	t.Parallel()
	a, b, _, _, _ := dialBackRoom(t)
	rooms, _ := a.r.List(context.Background())
	var room string
	for _, r := range rooms {
		if r.Label == "team" {
			room = r.ID
		}
	}
	s := NewScheduler(&Exchange{r: a.r}, SchedOpts{Jitter: func() float64 { return 0.5 }})
	for range 8 {
		s.failed(room, b.id, errUnreachable)
	}
	book := addrbook.NewBook()
	book.Replace(b.id, []string{"198.51.100.2:7423"}, *a.clock)
	sf, err := OpenSurface(context.Background(), a.m, a.r, SurfaceOpts{Name: "a", Book: book,
		Addrs: func() []string { return nil }, Network: Network{State: NetworkOutbound},
		Probe:     fakeProber{b.id + " 198.51.100.2:7423": wire.ProbeReached},
		OnReached: s.PeerContact})
	if err != nil {
		t.Fatal(err)
	}
	ps := s.peers[[2]string{room, b.id}]
	before := time.Until(ps.until)
	if before < time.Minute {
		t.Fatalf("setup: back-off %v", before)
	}
	if _, err := sf.NetCheck(context.Background()); err != nil {
		t.Fatal(err)
	}
	if d := time.Until(ps.until); d > SchedBackoffMin || ps.fails != 8 {
		t.Fatalf("after a net check that reached the peer: back-off %v, fails %d", d, ps.fails)
	}
}

type holeLink struct {
	wire.PullTransport
	hang *atomic.Bool
	hung *atomic.Int32
	kill chan struct{}
}

func (l *holeLink) Pull(ctx context.Context, peer string, q *wire.PullRequest) (*wire.PullResponse, error) {
	if l.hang.Load() {
		l.hung.Add(1)
		select {
		case <-l.kill:
		case <-ctx.Done():
		}
		return nil, errUnreachable
	}
	return l.PullTransport.Pull(ctx, peer, q)
}

func TestAPullHungOnADeadPathAcrossANetworkChangeDeliversARecordWithinSecondsOfTheNetworkReturning(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		a, b := newSNode(t, "a", net), newSNode(t, "b", net)
		room := sgroup(t, a, b)
		var hang atomic.Bool
		var hung atomic.Int32
		kill := make(chan struct{})
		a.x.t = &holeLink{net.link(a.id), &hang, &hung, kill}
		setDown(net, b.id, true)
		s := scheduleOne(t, net, a)
		net.run(t, 10*time.Minute)
		hang.Store(true)
		for i := 0; i < 10 && hung.Load() == 0; i++ {
			net.run(t, time.Minute)
		}
		if hung.Load() == 0 {
			t.Fatal("no pull was in flight on the dead path")
		}
		hang.Store(false)
		setDown(net, b.id, false)
		s.NetChanged("network")
		id := b.send(room, "after the network returned")
		close(kill)
		net.run(t, 5*time.Second)
		if !a.holds(room, id) {
			t.Fatal("the record was not delivered within 5 seconds of the network returning")
		}
	})
}

func TestARoomWhosePullBeganBeforeAChangeGetsTheResetAnotherRoomAlreadyGotWithoutWaitingOutTheFloor(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		a, b := newSNode(t, "a", net), newSNode(t, "b", net)
		s := NewScheduler(a.x, SchedOpts{Now: net.clock.Now, After: net.clock.After, Jitter: func() float64 { return 0.5 }})
		for range 9 {
			s.failed("r1", b.id, errUnreachable)
			s.failed("r2", b.id, errUnreachable)
		}
		time.Sleep(SchedBackoffMax + time.Minute)
		started := s.generation()
		for range 9 {
			s.failed("r1", b.id, errUnreachable)
		}
		s.NetChanged("network")
		stamp := s.resets[b.id].at
		s.failedAt("r2", b.id, errUnreachable, started)
		ps := s.peers[[2]string{"r2", b.id}]
		if d := ps.until.Sub(net.clock.Now()); ps.fails != 1 || d > SchedBackoffMin {
			t.Fatalf("the second room waited out the floor: fails %d, back-off %v", ps.fails, d)
		}
		if !s.resets[b.id].at.Equal(stamp) {
			t.Fatal("the room moved the machine's stamp")
		}
		time.Sleep(5 * time.Second)
		s.failedAt("r2", b.id, errUnreachable, started)
		if ps.fails != 2 {
			t.Fatalf("the same change reset the room twice: fails %d", ps.fails)
		}
	})
}
