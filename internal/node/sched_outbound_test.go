package node

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"math"
	"slices"
	"sync/atomic"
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

type hostile struct {
	gap                      time.Duration
	byOther, warm, heldFirst bool
	tamper                   func(resp *wire.PullResponse)
}

func (c hostile) run(t *testing.T) (minute, all int, tokens int64) {
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		net.oneWay = 50 * time.Millisecond
		a, h := newSNode(t, "a", net), newSNode(t, "h", net)
		ns := []*snode{a}
		writer := a
		var room string
		if c.byOther {
			o := newSNode(t, "c", net)
			room = sgroup(t, a, h, o)
			ns, writer = append(ns, o), o
		} else {
			room = sgroup(t, a, h)
		}
		var honest atomic.Bool
		honest.Store(c.heldFirst)
		h.x.after = func(d time.Duration) <-chan time.Time {
			if honest.Load() {
				return time.After(d)
			}
			ch := make(chan time.Time, 1)
			ch <- time.Now()
			return ch
		}
		if c.tamper != nil {
			net.memNet.mu.Lock()
			net.tamper = func(from, to string, resp *wire.PullResponse) {
				if from == a.id && to == h.id {
					c.tamper(resp)
				}
			}
			net.memNet.mu.Unlock()
		}
		start := net.clock.Now()
		schedule(t, net, ns...)
		if c.warm {
			net.run(t, time.Minute)
			honest.Store(false)
			start = net.clock.Now()
		}
		for net.clock.Now().Sub(start) < time.Minute {
			if c.gap == 0 {
				net.run(t, time.Minute)
				break
			}
			writer.send(room, "tick")
			net.run(t, c.gap)
		}
		minute, _ = requests(net.sent(), a.id, h.id, start, start.Add(time.Minute))
		all, _ = requests(net.sent(), a.id, h.id, time.Time{}, net.clock.Now().Add(time.Hour))
		tokens = a.x.budget.takenBy(h.id)
	})
	return minute, all, tokens
}

func (c hostile) check(t *testing.T, ceiling int) {
	t.Helper()
	minute, all, tokens := c.run(t)
	t.Logf("requests to the peer in the minute: %d (ceiling %d); in all %d, tokens %d", minute, ceiling, all, tokens)
	if minute > ceiling {
		t.Fatalf("%d requests in a minute, ceiling %d", minute, ceiling)
	}
	if int64(all) != tokens {
		t.Fatalf("%d requests to the peer, %d tokens taken and kept", all, tokens)
	}
}

func TestAHostilePeerGetsNoMoreThanTheBudget(t *testing.T) {
	t.Parallel()
	var k atomic.Int64
	progress := func(resp *wire.PullResponse) {
		if resp.Same {
			resp.Same, resp.Authors, resp.Digests = false, []string{"00"}, map[string]string{}
			resp.Sum = wire.Sum(resp.Digests)
		}
		sum := sha256.Sum256(fmt.Appendf(nil, "head %d", k.Add(1)))
		resp.Log.Heads, resp.Log.More = []string{hex.EncodeToString(sum[:])}, true
	}
	more := func(resp *wire.PullResponse) {
		if resp.Detail != nil || resp.Page != nil {
			resp.More = true
			return
		}
		sum := sha512.Sum384(fmt.Appendf(nil, "digest %d", k.Add(1)))
		resp.Same = false
		if len(resp.Authors) == 0 {
			resp.Authors = []string{"00"}
		}
		resp.Digests = map[string]string{resp.Authors[0]: hex.EncodeToString(sum[:])}
		resp.Sum, resp.Log.More = wire.Sum(resp.Digests), true
	}
	const gap = 50 * time.Millisecond
	for _, c := range []struct {
		name    string
		h       hostile
		ceiling int
	}{
		{"answers every wait at once, changes from this machine, from the start", hostile{gap: gap}, budgetCeiling},
		{"answers every wait at once, changes from another member, from the start", hostile{gap: gap, byOther: true}, budgetCeiling},
		{"answers every wait at once, changes from this machine, after a quiet minute", hostile{gap: gap, warm: true}, budgetCeiling},
		{"answers every wait at once, a quiet room", hostile{warm: true}, 10},
		{"held waits, then answers at once, changes from this machine", hostile{gap: gap, warm: true, heldFirst: true}, budgetCeiling},
		{"held waits, then answers at once, changes from another member", hostile{gap: gap, byOther: true, warm: true, heldFirst: true}, budgetCeiling},
		{"always reports progress, changes from this machine", hostile{gap: gap, warm: true, tamper: progress}, budgetCeiling},
		{"always reports progress, a quiet room", hostile{warm: true, tamper: progress}, budgetCeiling},
		{"always says more, changes from this machine", hostile{gap: gap, warm: true, tamper: more}, budgetCeiling},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			c.h.check(t, c.ceiling)
		})
	}
}

func TestAfterARefusalAWholeLogResentDeliversTheNewEntry(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		b, a := newSNode(t, "b", net), newSNode(t, "a", net)
		room := sgroup(t, b, a)
		ctx := context.Background()
		if _, err := b.x.Pull(ctx, room, a.id, PullOpts{}); err != nil {
			t.Fatal(err)
		}
		gen, _ := b.r.Gen(room)
		if err := b.x.answered(ctx, room, a.id, gen, &wire.PullRequest{Room: room}, wire.NotMember()); err != nil {
			t.Fatal(err)
		}
		q, err := proposeAnyKnown(b.r, ctx, room, Change{Kind: core.EntryAdd, Target: junkNode(1), Name: "j", History: true})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := b.r.Confirm(ctx, q.ID, true, ConfirmOpts{}); err != nil {
			t.Fatal(err)
		}
		st, err := b.x.Pull(ctx, room, a.id, PullOpts{Offer: true})
		if err != nil {
			t.Fatal(err)
		}
		if ast, _ := a.r.State(room); !slices.Contains(ast.Members, junkNode(1)) {
			t.Fatal("the entry was not delivered")
		}
		if st.Given == 0 {
			t.Fatalf("delivered, but the exchange counts no entries given: %+v", st)
		}
	})
}

func TestAPeerThatKeepsAnsweringWithNewHeadsDoesNotHoldAnExchangeInALoop(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		net.limit = 1000
		b, a := newSNode(t, "b", net), newSNode(t, "a", net)
		room := sgroup(t, b, a)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if _, err := b.x.Pull(ctx, room, a.id, PullOpts{}); err != nil {
			t.Fatal(err)
		}
		q, err := proposeAnyKnown(b.r, ctx, room, Change{Kind: core.EntryAdd, Target: junkNode(1), Name: "j", History: true})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := b.r.Confirm(ctx, q.ID, true, ConfirmOpts{}); err != nil {
			t.Fatal(err)
		}
		k := 0
		net.memNet.mu.Lock()
		net.tamper = func(_, _ string, resp *wire.PullResponse) {
			if resp.Same {
				resp.Same, resp.Authors, resp.Digests = false, []string{b.id}, map[string]string{}
				resp.Sum = wire.Sum(resp.Digests)
			}
			k++
			sum := sha256.Sum256(fmt.Appendf(nil, "head %d", k))
			resp.Log.Heads, resp.Log.More = []string{hex.EncodeToString(sum[:])}, true
		}
		net.memNet.mu.Unlock()
		n := len(net.sent())
		st, err := b.x.Pull(ctx, room, a.id, PullOpts{})
		got := len(net.sent()) - n
		t.Logf("requests: %d, stats %+v, err %v", got, st, err)
		if err != nil {
			t.Fatal(err)
		}
		if got > pullMaxRequests {
			t.Fatalf("%d requests in one exchange, cap %d", got, pullMaxRequests)
		}
	})
}

func TestAPeerWhoseDigestsKeepChangingAfterAnOfferDoesNotHoldAnExchangeInALoop(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		net.limit = 1000
		b, a := newSNode(t, "b", net), newSNode(t, "a", net)
		room := sgroup(t, b, a)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if _, err := b.x.Pull(ctx, room, a.id, PullOpts{}); err != nil {
			t.Fatal(err)
		}
		b.send(room, "offered")
		k := 0
		net.memNet.mu.Lock()
		net.tamper = func(_, _ string, resp *wire.PullResponse) {
			if resp.Detail != nil || resp.Page != nil || resp.More {
				return
			}
			k++
			sum := sha512.Sum384(fmt.Appendf(nil, "digest %d", k))
			resp.Same, resp.Authors = false, []string{b.id}
			resp.Digests = map[string]string{b.id: hex.EncodeToString(sum[:])}
			resp.Sum, resp.Log.More = wire.Sum(resp.Digests), true
		}
		net.memNet.mu.Unlock()
		n := len(net.sent())
		st, err := b.x.Pull(ctx, room, a.id, PullOpts{Offer: true})
		got := len(net.sent()) - n
		t.Logf("requests: %d, stats %+v, err %v", got, st, err)
		if st.Offered == 0 {
			t.Fatal("nothing offered: the test shows nothing")
		}
		if got > pullMaxRequests {
			t.Fatalf("%d requests in one exchange, cap %d", got, pullMaxRequests)
		}
	})
}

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
				ps[r], worst = arrived(t, net, b, r, ps[r], 2*time.Second, worst)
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
