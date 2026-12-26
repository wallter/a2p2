package node

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func change(t *testing.T, admin *snode, room string, c Change) {
	t.Helper()
	ctx := context.Background()
	q, err := proposeAnyKnown(admin.r, ctx, room, c)
	if err != nil {
		t.Fatal(err)
	}
	if res, err := admin.r.Confirm(ctx, q.ID, true, ConfirmOpts{}); err != nil || res.State != store.RequestApproved {
		t.Fatalf("confirm %+v: %+v %v", c, res, err)
	}
}

func fillers(t *testing.T, admin *snode, room string, n int) {
	t.Helper()
	admin.r.mu.Lock()
	rl := admin.r.rooms[room]
	seq, prev := int64(0), ""
	for id, v := range rl.ents {
		if rl.state[id].State == store.LogAccepted && v.Author() == admin.id && v.Fields().Seq > seq {
			seq, prev = v.Fields().Seq, id
		}
	}
	parents := acceptedHeads(rl)
	admin.r.mu.Unlock()
	var out [][]byte
	for i := range n {
		target := junkNode(100 + i)
		e, err := core.NewEntry(admin.m.key, core.EntryFields{Room: room, Seq: seq + 1, Prev: prev, Parents: parents,
			Kind: core.EntryAdd, Target: target, TargetKey: testKeys(target), Name: "filler", History: true, Created: admin.m.now()})
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, e.Wire())
		prev, seq = e.ID(), seq+1
		parents = []string{prev}
	}
	res, err := admin.r.Receive(context.Background(), room, 0, out...)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range res {
		if x.Disposition != "accepted" {
			t.Fatalf("filler: %s", x.Disposition)
		}
	}
}

func offerOf(t *testing.T, admin *snode, room string) [][]byte {
	t.Helper()
	ws, err := admin.r.Offer(room)
	if err != nil {
		t.Fatal(err)
	}
	return ws
}

func TestAPullsAnswerFromAPeerRemovedWhileItWasOnTheWayStoresNothing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		net := newRecNet()
		z, a, b := newSNode(t, "z", net), newSNode(t, "a", net), newSNode(t, "b", net)
		room := sgroup(t, z, a, b)
		if _, err := b.x.Pull(ctx, room, a.id, PullOpts{}); err != nil {
			t.Fatal(err)
		}
		change(t, z, room, Change{Kind: core.EntryRemove, Target: a.id})
		removal := offerOf(t, z, room)
		change(t, z, room, Change{Kind: core.EntryAdd, Target: junkNode(1), Name: "late", History: true})
		if _, err := a.r.Receive(ctx, room, 0, offerOf(t, z, room)...); err != nil {
			t.Fatal(err)
		}
		hit := false
		net.memNet.mu.Lock()
		net.lose = func(from, _ string, _ *wire.PullRequest, resp *wire.PullResponse) bool {
			if from == b.id && !hit {
				hit = true
				if len(resp.Log.Entries) == 0 {
					t.Error("the answer carries no log entries: the test shows nothing")
				}

				if _, err := b.r.Receive(ctx, room, 0, removal...); err != nil {
					t.Error(err)
				}
			}
			return false
		}
		net.memNet.mu.Unlock()
		_, err := b.x.Pull(ctx, room, a.id, PullOpts{})
		if !errors.Is(err, ErrPeerNotMember) {
			t.Fatalf("pull: %v, want ErrPeerNotMember", err)
		}
		st, err := b.r.State(room)
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(st.Members, a.id) {
			t.Fatal("the removal was not applied: the test shows nothing")
		}
		if slices.Contains(st.Members, junkNode(1)) {
			t.Fatal("the removed peer's entry was stored")
		}
		if got, want := len(offerOf(t, b, room)), len(removal); got != want {
			t.Fatalf("b holds %d log entries, want %d (the log up to the removal)", got, want)
		}
	})
}

func TestAPullWhoseLogRemovesThePeerAndAPageLaterAdmitsItAgainTakesTheWholeLog(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		net := newRecNet()
		z, a, b := newSNode(t, "z", net), newSNode(t, "a", net), newSNode(t, "b", net)
		room := sgroup(t, z, a, b)
		if _, err := b.x.Pull(ctx, room, a.id, PullOpts{}); err != nil {
			t.Fatal(err)
		}
		change(t, z, room, Change{Kind: core.EntryRemove, Target: a.id})
		for i := range wire.MaxLogEntries + 44 {
			change(t, z, room, Change{Kind: core.EntryAdd, Target: junkNode(100 + i), Name: "filler", History: true})
		}
		change(t, z, room, Change{Kind: core.EntryAdd, Target: a.id, Name: "again", History: true})
		whole := offerOf(t, z, room)
		if _, err := a.r.Receive(ctx, room, 0, whole...); err != nil {
			t.Fatal(err)
		}
		if st, _ := a.r.State(room); !slices.Contains(st.Members, a.id) {
			t.Fatal("a is not a member again: the test shows nothing")
		}
		id := a.send(room, "after the re-admission")
		st, err := b.x.Pull(ctx, room, a.id, PullOpts{})
		if err != nil {
			t.Fatalf("pull: %v (%+v)", err, st)
		}
		if st.Entries < 2 {
			t.Fatalf("the log came in %d batch(es), want two or more: the test shows nothing", st.Entries)
		}
		if got := len(offerOf(t, b, room)); got != len(whole) {
			t.Fatalf("b holds %d log entries, want %d", got, len(whole))
		}
		if !b.holds(room, id) {
			t.Fatal("the peer's record was not taken after its re-admission")
		}
	})
}

func TestAPullWhoseLogRemovesThePeerTakesNothingAfterThePageThatRemovesIt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		net := newRecNet()
		z, a, b := newSNode(t, "z", net), newSNode(t, "a", net), newSNode(t, "b", net)
		room := sgroup(t, z, a, b)
		if _, err := b.x.Pull(ctx, room, a.id, PullOpts{}); err != nil {
			t.Fatal(err)
		}
		before := len(offerOf(t, z, room))
		change(t, z, room, Change{Kind: core.EntryRemove, Target: a.id})
		for i := range wire.MaxLogEntries + 44 {
			change(t, z, room, Change{Kind: core.EntryAdd, Target: junkNode(100 + i), Name: "filler", History: true})
		}
		if _, err := a.r.Receive(ctx, room, 0, offerOf(t, z, room)...); err != nil {
			t.Fatal(err)
		}
		_, err := b.x.Pull(ctx, room, a.id, PullOpts{})
		if !errors.Is(err, ErrPeerNotMember) {
			t.Fatalf("pull: %v, want ErrPeerNotMember", err)
		}
		if got, want := len(offerOf(t, b, room)), before+wire.MaxLogEntries; got != want {
			t.Fatalf("b holds %d log entries, want %d (up to the first page)", got, want)
		}
	})
}

func requestsFrom(net *recNet, src string) func() []wire.PullRequest {
	var mu sync.Mutex
	var qs []wire.PullRequest
	net.memNet.mu.Lock()
	net.lose = func(from, _ string, q *wire.PullRequest, _ *wire.PullResponse) bool {
		if from == src {
			mu.Lock()
			qs = append(qs, *q)
			mu.Unlock()
		}
		return false
	}
	net.memNet.mu.Unlock()
	return func() []wire.PullRequest {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(qs)
	}
}

func TestARemovedPeerIsSentOnlyTheReadAndAnInterveningPageIsNotTaken(t *testing.T) {
	t.Parallel()
	const pageEntries = 12
	maxResponseBytes := wireMargin + pageEntries*11708 + 6*1024
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		net := newRecNet()
		z, a, b := newSNode(t, "z", net), newSNode(t, "a", net), newSNode(t, "b", net)
		z.x.maxResponseBytes = maxResponseBytes
		a.x.maxResponseBytes = maxResponseBytes
		b.x.maxResponseBytes = maxResponseBytes
		b.x.addrs = func() []string { return []string{"192.0.2.7:4100"} }
		room := sgroup(t, z, a, b)
		if _, err := b.x.Pull(ctx, room, a.id, PullOpts{}); err != nil {
			t.Fatal(err)
		}
		before := len(offerOf(t, z, room))
		change(t, z, room, Change{Kind: core.EntryRemove, Target: a.id})

		fillers(t, z, room, 3*pageEntries-1)
		change(t, z, room, Change{Kind: core.EntryAdd, Target: a.id, Name: "again", History: true})
		whole := offerOf(t, z, room)
		if _, err := a.r.Receive(ctx, room, 0, whole...); err != nil {
			t.Fatal(err)
		}
		fromA := a.send(room, "after the re-admission")
		mine := b.send(room, "b's own, which a lacks")
		got := requestsFrom(net, b.id)
		_, err := b.x.Pull(ctx, room, a.id, PullOpts{Offer: true})
		if !errors.Is(err, ErrPeerNotMember) {
			t.Fatalf("pull: %v, want ErrPeerNotMember", err)
		}
		qs := got()
		if len(qs) != 2 {
			t.Fatalf("%d requests, want the opening and one read", len(qs))
		}
		if q := qs[0]; len(q.Offer) == 0 || len(q.Addrs) == 0 {
			t.Fatalf("the opening carried no offer or addresses: the test shows nothing (%+v)", q)
		}
		heads, extra := func() ([]string, []string) {
			b.r.mu.Lock()
			defer b.r.mu.Unlock()
			return b.r.rooms[room].logHeads()
		}()
		want := wire.PullRequest{V: wire.PullVersion, Room: room, Sum: wire.Sum(nil), Log: wire.PullLog{Heads: heads, Extra: extra}, Date: qs[1].Date}
		if q := qs[1]; !reflect.DeepEqual(q, want) {
			t.Fatalf("the request to the removed peer:\n got %+v\nwant %+v", q, want)
		}
		if n := len(offerOf(t, b, room)); n != before+pageEntries {
			t.Fatalf("b holds %d log entries, want %d: the intervening page was taken", n, before+pageEntries)
		}
		if st, _ := b.r.State(room); slices.Contains(st.Members, a.id) {
			t.Fatal("a is a member at b through a page it sent as a non-member")
		}
		for range 4 {
			if _, err := b.x.Pull(ctx, room, z.id, PullOpts{}); err != nil {
				t.Fatal(err)
			}
		}
		if n := len(offerOf(t, b, room)); n != len(whole) {
			t.Fatalf("b holds %d log entries after pulling from z, want %d", n, len(whole))
		}
		if _, err := b.x.Pull(ctx, room, a.id, PullOpts{Offer: true}); err != nil {
			t.Fatal(err)
		}
		if !b.holds(room, fromA) || !a.holds(room, mine) {
			t.Fatal("after the re-admission the records did not cross")
		}
	})
}

func TestARequestQueuedWhenItsPeerIsRemovedIsNeverSent(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		net := newRecNet()
		z, a, b := newSNode(t, "z", net), newSNode(t, "a", net), newSNode(t, "b", net)
		room := sgroup(t, z, a, b)
		b.send(room, "an offer for a")
		var held []*pullTicket
		for range PullBudgetSlots {
			tk, err := b.x.budget.admit(ctx, a.id, nil)
			if err != nil {
				t.Fatal(err)
			}
			held = append(held, tk)
		}
		done := make(chan error, 1)
		go func() {
			_, err := b.x.Pull(ctx, room, a.id, PullOpts{Offer: true})
			done <- err
		}()
		synctest.Wait()
		change(t, z, room, Change{Kind: core.EntryRemove, Target: a.id})
		if _, err := b.r.Receive(ctx, room, 0, offerOf(t, z, room)...); err != nil {
			t.Fatal(err)
		}
		for _, tk := range held {
			tk.done()
		}
		if err := <-done; !errors.Is(err, ErrPeerNotMember) {
			t.Fatalf("pull: %v, want ErrPeerNotMember", err)
		}
		if n, _ := requests(net.sent(), b.id, a.id, time.Time{}, time.Now().Add(time.Hour)); n != 0 {
			t.Fatalf("%d requests sent to the removed peer", n)
		}
		if got := b.x.budget.takenBy(a.id); got != int64(PullBudgetSlots) {
			t.Fatalf("%d tokens kept, want %d (the queued request's went back)", got, PullBudgetSlots)
		}
	})
}

func TestAnAuthorAdmittedByTheOpeningAnswerIsAskedInTheSameRound(t *testing.T) {
	t.Parallel()
	a, b, _, room := pairWithHistory(t)
	b.mustPull(room, a, PullOpts{})
	c := newLNode(t, "c", a.clock)
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "sea", History: true})
	c.pin(room, a.lnode)
	c.pull(room, a.lnode)
	c.register("carol")
	id := c.send(room, "carol", "hi")
	for _, r := range c.records(room) {
		a.take(r)
	}
	st := b.mustPull(room, a, PullOpts{})
	if _, ok := b.held(room, id); !ok || st.Rounds != 2 {
		t.Fatalf("pull: %+v", st)
	}
}
