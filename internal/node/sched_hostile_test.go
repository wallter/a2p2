package node

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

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
