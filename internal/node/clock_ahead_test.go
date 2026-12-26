package node

import (
	"testing"
	"time"
)

func TestMessagesWrittenAfterAClockAheadWasSetRightArrive(t *testing.T) {
	t.Parallel()
	ca, cb := lclock(), lclock()
	net := newMemNet()
	a, b := newPNode(t, net, "a", newLNode(t, "a", ca)), newPNode(t, net, "b", newLNode(t, "b", cb))
	room := a.create("team")
	a.change(room, Change{Kind: "add", Target: b.id, Name: b.name, History: true})
	b.pin(room, a.lnode)
	b.pull(room, a.lnode)
	a.register("alice")
	b.register("bob")
	pass := func(d time.Duration) { *ca, *cb = ca.Add(d), cb.Add(d) }
	got := func(want ...string) {
		t.Helper()
		b.mustPull(room, a, PullOpts{Offer: true})
		for _, id := range want {
			if why, body := b.kept(room, id); why != "live" || !body {
				t.Errorf("%s has not arrived: %q", id, why)
			}
		}
		if n := len(b.records(room)); n != len(want) {
			t.Errorf("b holds %d records, want %d", n, len(want))
		}
	}
	one := a.send(room, "alice", "right")
	pass(time.Minute)
	*ca = ca.Add(3 * day)
	two := a.send(room, "alice", "three days ahead")
	pass(time.Minute)
	ahead := a.send(room, "alice", "and one more")
	got(one)
	pass(time.Minute)
	*ca = ca.Add(-3 * day)
	three := a.send(room, "alice", "right again")
	pass(time.Minute)
	four := a.send(room, "alice", "and more")
	got(one, three, four)
	a.restartP()
	pass(time.Minute)
	five := a.send(room, "alice", "after a new start")
	got(one, three, four, five)
	pass(2*day + time.Hour)
	got(one, two, ahead, three, four, five)
	six := a.send(room, "alice", "all ends in one")
	got(one, two, ahead, three, four, five, six)
	if hs, err := a.r.heads(t.Context(), room); err != nil || len(hs[a.id]) != 1 {
		t.Errorf("heads %v %v", hs, err)
	}
}

// A board without a battery begins each start in 1970 and writes before its
// clock is set. Its streams must not end up as too many for the members.
func TestAClockThatStartsFarBehindEachTimeStaysUnderTheBoundOfHeads(t *testing.T) {
	t.Parallel()
	ca, cb := lclock(), lclock()
	net := newMemNet()
	a, b := newPNode(t, net, "a", newLNode(t, "a", ca)), newPNode(t, net, "b", newLNode(t, "b", cb))
	room := a.create("team")
	a.change(room, Change{Kind: "add", Target: b.id, Name: b.name, History: true})
	b.pin(room, a.lnode)
	b.pull(room, a.lnode)
	a.register("alice")
	for i := range 40 {
		right := *cb
		*ca = time.Unix(int64(i), 0)
		a.restartP()
		a.send(room, "alice", "in 1970")
		*ca = right
		a.send(room, "alice", "and in the right year")
		*ca, *cb = ca.Add(time.Hour), cb.Add(time.Hour)
	}
	b.mustPull(room, a, PullOpts{Offer: true})
	if n := len(b.records(room)); n != 80 {
		t.Fatalf("b holds %d of 80", n)
	}
}

func TestAFutureRecordLeavesNoSeenAndIsTakenOnceTheClockAllows(t *testing.T) {
	t.Parallel()
	a, b, _, room, aclock, bclock := pairWithClocks(t)
	*aclock = aclock.Add(30 * time.Hour)
	id := a.send(room, "alice", "from the future")
	st := b.mustPull(room, a, PullOpts{})
	if _, ok := b.held(room, id); ok {
		t.Fatalf("a record 30 h ahead was taken: %+v", st)
	}
	gen, _ := b.r.Gen(room)
	if _, ok := b.x.seenOf([2]string{room, a.id}, gen); ok {
		t.Fatalf("seen kept after a refusal: %+v", st)
	}
	b.mustPull(room, a, PullOpts{})
	*bclock = bclock.Add(30 * time.Hour)
	st = b.mustPull(room, a, PullOpts{})
	if _, ok := b.held(room, id); !ok {
		t.Fatalf("the record was not taken once the clock allowed: %+v", st)
	}
}
