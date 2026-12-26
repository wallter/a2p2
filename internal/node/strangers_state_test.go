package node

import (
	"context"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func TestSharesRoomDoesNotWaitForTheRoomsLock(t *testing.T) {
	t.Parallel()
	a, b, _, _ := pairWithHistory(t)
	a.r.mu.Lock()
	done := make(chan bool, 2)
	go func() { done <- a.r.SharesRoom(b.id); done <- a.r.SharesRoom(junkNode(1)) }()
	var got []bool
	for range 2 {
		select {
		case v := <-done:
			got = append(got, v)
		case <-time.After(30 * time.Second):
			a.r.mu.Unlock()
			t.Fatal("SharesRoom waited for the rooms lock")
		}
	}
	a.r.mu.Unlock()
	if !got[0] || got[1] {
		t.Fatalf("member %v, stranger %v", got[0], got[1])
	}
}

func exchangeSizes(x *Exchange) [4]int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return [4]int{len(x.heard), len(x.evidence), len(x.pages), len(x.lastEx)}
}

func strangerOpening(room string, heads []string) *wire.PullRequest {
	return &wire.PullRequest{V: wire.PullVersion, Room: room, Sum: wire.Sum(nil), Log: wire.PullLog{Heads: heads},
		Addrs: []string{"127.0.0.1:22", "198.51.100.7:7423"}}
}

func TestPullsFromKeysThatAreNotMembersKeepNoStateAndDoNotWaitForTheRoomsLock(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b, _, room := pairWithHistory(t)
	a.opts.Book = addrbook.NewBook()
	a.attach()
	b.mustPull(room, a, PullOpts{})
	heads, _ := a.r.rooms[room].logHeads()
	before := exchangeSizes(a.x)
	for i := range 1000 {
		if _, err := a.x.Serve(ctx, junkNode(i), strangerOpening(room, heads)); !isNotMember(err) {
			t.Fatalf("stranger %d: %v", i, err)
		}
	}
	if after := exchangeSizes(a.x); after != before {
		t.Fatalf("a thousand strangers changed what the exchange keeps from %v to %v", before, after)
	}
	if got := a.opts.Book.Addrs(junkNode(0)); got != nil {
		t.Fatalf("a stranger's addresses were kept: %v", got)
	}
	a.r.mu.Lock()
	done := make(chan error, 1)
	go func() {
		_, err := a.x.Serve(ctx, junkNode(5000), strangerOpening(room, heads))
		done <- err
	}()
	select {
	case err := <-done:
		a.r.mu.Unlock()
		if !isNotMember(err) {
			t.Fatalf("while the rooms lock was held: %v", err)
		}
	case <-time.After(30 * time.Second):
		a.r.mu.Unlock()
		t.Fatal("a stranger's pull waited for the rooms lock")
	}
}

func TestTidyDropsWhatTheExchangeKeptOfAPeerRemovedHere(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b, net, room := pairWithHistory(t)
	c := newPNode(t, net, "c", newLNode(t, "c", a.clock))
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "cee", History: true})
	c.pin(room, a.lnode)
	c.pull(room, a.lnode)
	b.mustPull(room, a, PullOpts{})
	c.mustPull(room, a, PullOpts{})

	fake := map[string][]wire.StreamDetail{a.id: {{E: "00000000000000f1", C: 3}, {E: "00000000000000f2", C: 3}}}
	if _, err := a.st.Exchange(ctx, room, 0, func(tx *store.Tx) error {
		return observe(tx, room, b.id, a.r.rooms[room].st, detailRows(fake), store.PeerLog{}, a.m.now(), false)
	}); err != nil {
		t.Fatal(err)
	}
	hints := func() int {
		n := 0
		var ss []store.Stream
		if err := a.st.View(ctx, func(rd *store.Reader) (err error) { ss, err = rd.Streams(room); return err }); err != nil {
			t.Fatal(err)
		}
		for _, s := range ss {
			if s.Contig == 0 {
				n++
			}
		}
		return n
	}
	if hints() != 2 {
		t.Fatalf("%d hints, want 2", hints())
	}
	a.x.tidy(ctx)
	if hints() != 2 {
		t.Fatal("a current member's hints were dropped")
	}
	a.change(room, Change{Kind: core.EntryRemove, Target: b.id})
	a.x.tidy(ctx)
	a.x.mu.Lock()
	for _, m := range []any{a.x.heard, a.x.lastEx} {
		switch m := m.(type) {
		case map[[2]string][]string:
			if _, ok := m[[2]string{room, b.id}]; ok {
				t.Error("heard kept for a removed peer")
			}
		case map[[2]string]time.Time:
			if _, ok := m[[2]string{room, b.id}]; ok {
				t.Error("last exchange kept for a removed peer")
			}
			if _, ok := m[[2]string{room, c.id}]; !ok {
				t.Error("a member's last exchange was dropped")
			}
		}
	}
	a.x.mu.Unlock()
	if hints() != 0 {
		t.Fatalf("%d hints of a removed peer kept", hints())
	}
	if _, obs := observedOf(t, a, room, b.id); len(obs) != 0 {
		t.Fatalf("observed reports of a removed peer kept: %+v", obs)
	}
	if _, obs := observedOf(t, a, room, c.id); len(obs) == 0 {
		t.Fatal("a member's observed reports were dropped")
	}
}
