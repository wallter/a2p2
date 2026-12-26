package node

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func TestAMessageWithdrawnBetweenBuildAndReleaseIsNotSent(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	id := a.send(room, "alice", "secret")
	fired := onDetail(a.x, b.id, func(room string) {
		if _, err := a.m.Withdraw(context.Background(), room, "alice", id); err != nil {
			t.Fatal(err)
		}
	})
	b.mustPull(room, a, PullOpts{})
	if *fired != 1 {
		t.Fatal("no data page was built")
	}
	if slices.Contains(net.pageText, id) {
		t.Fatal("the withdrawn text was released")
	}
	if h, ok := b.held(room, id); ok && h.Record.Body() != nil {
		t.Fatal("the peer holds the withdrawn text")
	}
}

func TestAnAuthorVoidedBetweenBuildAndReleaseIsNotSent(t *testing.T) {
	t.Parallel()
	al, bl, room := twoAdmins(t)
	net := newMemNet()
	a := newPNode(t, net, "a", al)
	d := newPNode(t, net, "d", newLNode(t, "d", al.clock))
	a.change(room, Change{Kind: core.EntryAdd, Target: d.id, Name: "dee", History: true})
	d.pin(room, al)
	d.pull(room, al)
	bl.pull(room, al)
	c := newLNode(t, "c", al.clock)
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "sea", History: true})
	c.pin(room, al)
	c.pull(room, al)
	c.register("carol")
	c.send(room, "carol", "from c")
	for _, r := range c.records(room) {
		a.take(r)
	}
	fired := onDetail(a.x, d.id, func(room string) {
		a.change(room, Change{Kind: core.EntryRemove, Target: c.id})
		bl.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "sea"})
		bl.change(room, Change{Kind: core.EntryRemove, Target: c.id})
		al.pull(room, bl)
		if slices.Contains(a.state(room).Admitted, c.id) {
			t.Fatal("c is still admitted")
		}
	})
	l := capture(net)
	_, _ = d.pullFrom(room, a, PullOpts{})
	if *fired != 1 {
		t.Fatal("no data page was built")
	}
	for _, resp := range l.resps {
		for _, w := range resp.Page {
			if r, err := core.ParseRecord(w); err != nil || r.Author() == c.id {
				t.Fatalf("a record of the voided author went out: %v", err)
			}
		}
	}
}

func TestALeaveAndRejoinBetweenBuildAndReleaseReleasesNothingOfTheOldGeneration(t *testing.T) {
	t.Parallel()
	a, b, _, room := pairWithHistory(t)
	id := a.send(room, "alice", "x")
	create := a.r.rooms[room].ents[a.r.rooms[room].createID].Wire()
	fired := onDetail(a.x, b.id, func(room string) {
		if err := a.r.Leave(context.Background(), room); err != nil {
			t.Fatal(err)
		}
		if _, err := a.r.PinRoom(context.Background(), create); err != nil {
			t.Fatal(err)
		}
	})
	_, err := b.pullFrom(room, a, PullOpts{})
	var pe *wire.PullError
	if *fired != 1 || !errors.As(err, &pe) || pe.Code != wire.CodeNotMember {
		t.Fatalf("pull: fired %d, %v", *fired, err)
	}
	if _, ok := b.held(room, id); ok {
		t.Fatal("a record built in the old generation was released")
	}
}

func TestTextThatExpiresBetweenBuildAndReleaseIsNotSent(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	id := a.send(room, "alice", "nearly thirty days old")
	*a.clock = a.clock.Add(store.Retention - time.Minute)
	fired := onDetail(a.x, b.id, func(string) { *a.clock = a.clock.Add(2 * time.Minute) })
	b.mustPull(room, a, PullOpts{})
	if *fired != 1 {
		t.Fatal("no data page was built")
	}
	if slices.Contains(net.pageText, id) {
		t.Fatal("text past its retention was released")
	}
}
