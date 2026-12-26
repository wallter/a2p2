package node

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func requested(log []sent, from string) map[string]bool {
	out := map[string]bool{}
	for _, s := range log {
		if s.from == from {
			out[s.to] = true
		}
	}
	return out
}

func TestTheRotatingAnchorSkipsMembersWithNoAddressAndTakesOneThatGainsOne(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		a := newSNode(t, "a", net)
		b, c, d := newSNode(t, "b", net), newSNode(t, "c", net), newSNode(t, "d", net)
		sgroup(t, a, b, c, d)
		a.x.book = addrbook.NewBook()
		a.x.book.Learn(b.id, []string{"b.test:7443"}, net.clock.Now())
		schedule(t, net, a)
		net.run(t, 10*time.Minute)
		got := requested(net.sent(), a.id)
		if !got[b.id] || got[c.id] || got[d.id] {
			t.Fatalf("with an address for b only, a asked %v", got)
		}

		a.x.book.Learn(c.id, []string{"c.test:7443"}, net.clock.Now())
		net.run(t, 5*time.Minute)
		got = requested(net.sent(), a.id)
		if !got[c.id] || got[d.id] {
			t.Fatalf("after c gained an address, a asked %v", got)
		}
	})

	synctest.Test(t, func(t *testing.T) {
		net := newRecNet()
		a, b, c := newSNode(t, "a", net), newSNode(t, "b", net), newSNode(t, "c", net)
		sgroup(t, a, b, c)
		a.x.book = addrbook.NewBook()
		schedule(t, net, a)
		net.run(t, 10*time.Minute)
		got := requested(net.sent(), a.id)
		if !slices.Equal([]bool{got[b.id], got[c.id]}, []bool{true, true}) {
			t.Fatalf("with no address held, a asked %v", got)
		}
	})
}

func TestAHintOfAMemberNotHeardFromForADayAgesOut(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b, _, room := pairWithHistory(t)
	b.mustPull(room, a, PullOpts{})
	report := func() {
		fake := map[string][]wire.StreamDetail{a.id: {{E: "00000000000000f1", C: 3}}}
		if _, err := a.st.Exchange(ctx, room, 0, func(tx *store.Tx) error {
			return observe(tx, room, b.id, a.r.rooms[room].st, detailRows(fake), store.PeerLog{}, a.m.now(), false)
		}); err != nil {
			t.Fatal(err)
		}
	}
	waiting := func() bool {
		var ss []store.Stream
		if err := a.st.View(ctx, func(rd *store.Reader) (err error) { ss, err = rd.Streams(room); return err }); err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(ss, func(s store.Stream) bool { return s.Epoch == "00000000000000f1" })
	}
	report()
	*a.clock = a.clock.Add(hintLife - time.Minute)
	a.x.tidy(ctx)
	if !waiting() {
		t.Fatal("a hint went before hintLife")
	}
	*a.clock = a.clock.Add(2 * time.Minute)
	a.x.tidy(ctx)
	if waiting() {
		t.Fatal("a hint of a member silent for a day is still kept")
	}
	report()
	if !waiting() {
		t.Fatal("its next report did not set the hint again")
	}
}

func TestALaptopMutedByItsOnlyListenerAsksAgainAfterABackOff(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b, _, room := pairWithHistory(t)
	b.mustPull(room, a, PullOpts{})
	heads, _ := b.r.rooms[room].logHeads()
	if err := a.r.Leave(ctx, room); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := b.pullFrom(room, a, PullOpts{}); !isNotMember(err) {
			t.Fatalf("pull from a listener without the room: %v", err)
		}
	}
	if !b.x.muted(room, a.id, heads) {
		t.Fatal("not muted after two refusals")
	}
	a.pin(room, b.lnode)
	a.pull(room, b.lnode)
	*b.clock = b.clock.Add(muteMin - time.Second)
	if !b.x.muted(room, a.id, heads) {
		t.Fatal("the mute ended early")
	}
	if _, ok := b.x.NotMemberSince(room)[a.id]; !ok {
		t.Fatal("not shown as a peer that may have removed this machine")
	}
	*b.clock = b.clock.Add(2 * time.Second)
	if b.x.muted(room, a.id, heads) {
		t.Fatal("still muted after 5 minutes")
	}
	if _, err := b.pullFrom(room, a, PullOpts{}); err != nil {
		t.Fatalf("after the mute: %v", err)
	}
	if len(b.x.NotMemberSince(room)) != 0 {
		t.Fatal("a success left the refusal shown")
	}

	if got := []time.Duration{muteFor(1), muteFor(2), muteFor(3), muteFor(10)}; !slices.Equal(got,
		[]time.Duration{5 * time.Minute, 10 * time.Minute, 20 * time.Minute, time.Hour}) {
		t.Fatalf("mute lengths %v", got)
	}
}
