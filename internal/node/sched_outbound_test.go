package node

import (
	"context"
	"fmt"
	"math"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

const budgetCeiling = int(PullBudgetBurst + 60*PullBudgetRate)

var tokenGap = time.Duration(math.Ceil(float64(time.Second) / PullBudgetRate))

func outboundPair(t *testing.T, oneWay time.Duration) (net *recNet, a, b *snode, room string) {
	t.Helper()
	net = newRecNet()
	net.oneWay = oneWay
	a, b = newSNode(t, "a", net), newSNode(t, "b", net)
	room = sgroup(t, a, b)
	net.memNet.mu.Lock()
	net.noInbound[b.id] = true
	net.memNet.mu.Unlock()
	schedule(t, net, a, b)
	net.run(t, time.Minute)
	return net, a, b, room
}

func sendEvery(t *testing.T, net *recNet, a, b *snode, room string, n int, gap, bound time.Duration) {
	t.Helper()
	for i := range n {
		at := net.clock.Now()
		id := b.send(room, "message")
		awaitAt(t, net, a, room, id, at, bound, fmt.Sprintf("message %d of %d (every %v)", i+1, n, gap))
		if rest := gap - net.clock.Now().Sub(at); rest > 0 {
			net.run(t, rest)
		}
	}
}

func awaitAt(t *testing.T, net *recNet, a *snode, room, id string, at time.Time, bound time.Duration, what string) {
	t.Helper()
	for !a.holds(room, id) {
		if took := net.clock.Now().Sub(at); took > bound {
			t.Fatalf("%s not at %s %v after it was sent", what, a.name, took)
		}
		net.run(t, 10*time.Millisecond)
	}
}

func requests(log []sent, src, dst string, from, to time.Time) (n, offers int) {
	for _, s := range log {
		if s.from == src && s.to == dst && !s.at.Before(from) && s.at.Before(to) {
			n++
			if s.offer > 0 {
				offers++
			}
		}
	}
	return n, offers
}

type pending struct {
	id string
	at time.Time
}

func arrived(t *testing.T, net *recNet, r *snode, room string, ps []pending, bound time.Duration, worst time.Duration) ([]pending, time.Duration) {
	t.Helper()
	now := net.clock.Now()
	out := ps[:0]
	for _, p := range ps {
		took := now.Sub(p.at)
		if r.holds(room, p.id) {
			worst = max(worst, took)
			continue
		}
		if took > bound {
			t.Fatalf("a message sent at %v not at %s after %v", p.at, r.name, took)
		}
		out = append(out, p)
	}
	return out, worst
}

func TestAnOutboundOnlyMachinesMessagesReachTheListenerAtOnceAtAnyPace(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name       string
		oneWay     time.Duration
		n          int
		gap, bound time.Duration
	}{
		{"burst 5 ms apart", 0, 50, 5 * time.Millisecond, 2*tokenGap + 50*time.Millisecond},
		{"human pace, every 2 s", 0, 30, 2 * time.Second, 50 * time.Millisecond},
		{"one every 70 s, past a whole wait", 0, 5, 70 * time.Second, 50 * time.Millisecond},

		{"human pace, 50 ms each way", 50 * time.Millisecond, 30, 2 * time.Second, 60 * time.Millisecond},

		{"burst 20 ms apart, 50 ms each way", 50 * time.Millisecond, 50, 20 * time.Millisecond, 3*50*time.Millisecond + 20*time.Millisecond},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				net, a, b, room := outboundPair(t, c.oneWay)
				sendEvery(t, net, a, b, room, c.n, c.gap, c.bound)
				net.run(t, time.Hour)
				sendEvery(t, net, a, b, room, 1, 0, c.bound)
			})
		})
	}
}

func TestOnASlowLinkEveryMessageArrivesWhileWritesContinue(t *testing.T) {
	t.Parallel()
	for _, oneWay := range []time.Duration{time.Second, 3 * time.Second} {
		for _, gap := range []time.Duration{200 * time.Millisecond, 2 * time.Second} {
			t.Run(fmt.Sprintf("%v each way, a write every %v", oneWay, gap), func(t *testing.T) {
				t.Parallel()
				synctest.Test(t, func(t *testing.T) {
					net, a, b, room := outboundPair(t, oneWay)
					bound := 3*oneWay + gap + 100*time.Millisecond
					start := net.clock.Now()
					var ps []pending
					var worst time.Duration
					n := 0
					for net.clock.Now().Sub(start) < time.Minute {
						ps = append(ps, pending{b.send(room, "slow"), net.clock.Now()})
						n++
						net.run(t, gap)
						ps, worst = arrived(t, net, a, room, ps, bound, worst)
					}
					for len(ps) > 0 {
						net.run(t, 100*time.Millisecond)
						ps, worst = arrived(t, net, a, room, ps, bound, worst)
					}
					reqs, offers := requests(net.sent(), b.id, a.id, start, net.clock.Now())
					t.Logf("%d messages, worst %v (bound %v), %d requests, %d with offers", n, worst, bound, reqs, offers)
					if per := float64(reqs) / net.clock.Now().Sub(start).Minutes(); per > float64(budgetCeiling) {
						t.Fatalf("%.0f requests a minute, budget %d", per, budgetCeiling)
					}
				})
			})
		}
	}
}

func TestABurstOfTwoThousandMessagesArrivesInAFewExchanges(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net, a, b, room := outboundPair(t, 5*time.Millisecond)
		start := net.clock.Now()
		ids := make([]string, 0, 2000)
		for range 2000 {
			ids = append(ids, b.send(room, "burst"))
			time.Sleep(time.Millisecond)
		}
		last := net.clock.Now()
		for _, id := range ids {
			awaitAt(t, net, a, room, id, last, 2*time.Second, "a message of the burst")
		}
		reqs, offers := requests(net.sent(), b.id, a.id, start, net.clock.Now())
		t.Logf("written in %v, all at a %v after the last, %d requests, %d with offers", last.Sub(start), net.clock.Now().Sub(last), reqs, offers)
		if reqs > 150 {
			t.Fatalf("%d requests for the burst, want at most 150", reqs)
		}
	})
}

func TestAnHonestPairWritingEvery50MsStaysWithinTheBudgetAndDeliversEverything(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		net.oneWay = 5 * time.Millisecond
		a, b := newSNode(t, "a", net), newSNode(t, "b", net)
		room := sgroup(t, a, b)
		schedule(t, net, a, b)
		net.run(t, time.Minute)
		start := net.clock.Now()
		const window = 5 * time.Second
		var toA, toB []pending
		var worst time.Duration
		for net.clock.Now().Sub(start) < window {
			toB = append(toB, pending{a.send(room, "from a"), net.clock.Now()})
			toA = append(toA, pending{b.send(room, "from b"), net.clock.Now()})
			net.run(t, 50*time.Millisecond)
			toB, worst = arrived(t, net, b, room, toB, time.Second, worst)
			toA, worst = arrived(t, net, a, room, toA, time.Second, worst)
		}
		for len(toA)+len(toB) > 0 {
			net.run(t, 10*time.Millisecond)
			toB, worst = arrived(t, net, b, room, toB, time.Second, worst)
			toA, worst = arrived(t, net, a, room, toA, time.Second, worst)
		}
		ceiling := int(PullBudgetBurst + int(window.Seconds())*PullBudgetRate)
		ab, _ := requests(net.sent(), a.id, b.id, start, start.Add(window))
		ba, _ := requests(net.sent(), b.id, a.id, start, start.Add(window))
		t.Logf("worst delay %v; requests in the window a to b %d, b to a %d (ceiling %d)", worst, ab, ba, ceiling)
		if ab > ceiling || ba > ceiling {
			t.Fatalf("requests in the window: a to b %d, b to a %d; ceiling %d", ab, ba, ceiling)
		}
	})
}

func TestTwoListeningMachinesTakingTurnsEveryTwoSecondsReachEachOtherAtOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		a, b := newSNode(t, "a", net), newSNode(t, "b", net)
		room := sgroup(t, a, b)
		schedule(t, net, a, b)
		net.run(t, time.Minute)
		for i := range 30 {
			w, r := a, b
			if i%2 == 1 {
				w, r = b, a
			}
			sendEvery(t, net, r, w, room, 1, 2*time.Second, 50*time.Millisecond)
		}
	})
}

func TestInAThreeMemberRoomAnOutboundOnlyMachinesMessagesArriveAtOnce(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (*recNet, *snode, *snode, *snode, string) {
		net := newRecNet()
		a, b, c := newSNode(t, "a", net), newSNode(t, "b", net), newSNode(t, "c", net)
		room := sgroup(t, a, b, c)
		net.memNet.mu.Lock()
		net.noInbound[b.id] = true
		net.memNet.mu.Unlock()
		return net, a, b, c, room
	}
	t.Run("one member offline", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			net, a, b, c, room := setup(t)
			net.memNet.mu.Lock()
			net.down[c.id] = true
			net.memNet.mu.Unlock()
			schedule(t, net, a, b)
			net.run(t, time.Minute)
			sendEvery(t, net, a, b, room, 30, 2*time.Second, 50*time.Millisecond)
		})
	})
	t.Run("another member writing too", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			net, a, b, c, room := setup(t)
			schedule(t, net, a, b, c)
			net.run(t, time.Minute)
			for i := range 30 {
				if i%3 == 2 {
					at := net.clock.Now()
					id := c.send(room, "from c")
					awaitAt(t, net, b, room, id, at, 50*time.Millisecond, fmt.Sprintf("c's message %d", i))
				} else {
					at := net.clock.Now()
					id := b.send(room, "from b")
					awaitAt(t, net, a, room, id, at, 50*time.Millisecond, fmt.Sprintf("b's message %d", i))
					awaitAt(t, net, c, room, id, at, 50*time.Millisecond, fmt.Sprintf("b's message %d", i))
				}
				net.run(t, 2*time.Second)
			}
		})
	})
}

func TestAWriteDuringABackOffGoesWhenItEndsAndTheNextAtOnce(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		err   func() error
		retry time.Duration
	}{
		{"after a failure", func() error { return errUnreachable }, time.Second},
		{"after a 429", func() error {
			e := wire.Refuse(429, wire.CodeRateLimited, "")
			e.RetryAfter = 3 * time.Second
			return e
		}, 3 * time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				net, a, b, room := outboundPair(t, 0)
				refusing := true
				net.mu.Lock()
				net.refuse = func(from, _ string, q *wire.PullRequest) error {
					if from == b.id && refusing && len(q.Offer) > 0 {
						refusing = false
						return c.err()
					}
					return nil
				}
				net.mu.Unlock()
				n := len(net.sent())
				at := net.clock.Now()
				id := b.send(room, "during a back-off")
				net.settle(t)
				if a.holds(room, id) {
					t.Fatal("delivered through the refusal")
				}
				awaitAt(t, net, a, room, id, at, c.retry+20*time.Millisecond, "the write")
				log := from(net.sent()[n:], b.id)
				if len(log) < 2 || log[1].at.Sub(log[0].at) != c.retry {
					t.Fatalf("retry after %v, want %v: %+v", log[1].at.Sub(log[0].at), c.retry, log)
				}
				sendEvery(t, net, a, b, room, 10, 2*time.Second, 50*time.Millisecond)
			})
		})
	}
}

func TestAnOutboundOnlyAdminsMembershipChangesReachTheListenerAtOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		b, a := newSNode(t, "b", net), newSNode(t, "a", net)
		room := sgroup(t, b, a)
		net.memNet.mu.Lock()
		net.noInbound[b.id] = true
		net.memNet.mu.Unlock()
		schedule(t, net, a, b)
		net.run(t, time.Minute)
		ctx := context.Background()
		for i := range 6 {
			at := net.clock.Now()
			q, err := proposeAnyKnown(b.r, ctx, room, Change{Kind: core.EntryAdd, Target: junkNode(i), Name: fmt.Sprintf("j%d", i), History: true})
			if err != nil {
				t.Fatal(err)
			}
			if c, err := b.r.Confirm(ctx, q.ID, true, ConfirmOpts{}); err != nil || c.State != store.RequestApproved {
				t.Fatalf("confirm: %+v %v", c, err)
			}
			for {
				st, err := a.r.State(room)
				if err != nil {
					t.Fatal(err)
				}
				if slices.Contains(st.Members, junkNode(i)) {
					break
				}
				if took := net.clock.Now().Sub(at); took > 50*time.Millisecond {
					t.Fatalf("change %d not at a %v after it was signed", i+1, took)
				}
				net.run(t, 10*time.Millisecond)
			}
			net.run(t, 3*time.Second)
			sendEvery(t, net, a, b, room, 1, 7*time.Second, 50*time.Millisecond)
		}
	})
}
