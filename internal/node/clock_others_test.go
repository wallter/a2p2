package node

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

func TestAMemberWhoseMessagesWaitForTheirDateIsNamedWithTheTime(t *testing.T) {
	t.Parallel()
	ca, cb := lclock(), lclock()
	net := newMemNet()
	a, b := newPNode(t, net, "a", newLNode(t, "a", ca)), newPNode(t, net, "b", newLNode(t, "b", cb))
	room := a.create("team")
	a.change(room, Change{Kind: "add", Target: b.id, Name: "laptop", History: true})
	b.pin(room, a.lnode)
	b.pull(room, a.lnode)
	a.register("alice")
	b.register("bob")
	*ca = ca.Add(3 * day)
	a.send(room, "alice", "three days ahead")
	a.send(room, "alice", "and one more")
	b.mustPull(room, a, PullOpts{Offer: true})

	as := b.r.aheadAlerts()
	if len(as) != 1 || as[0].Kind != AlertClock || as[0].Room != room {
		t.Fatalf("alerts %+v", as)
	}
	want := "are dated 3d ahead of the clock of this computer. They are not taken before 2026-04-03 09:0"
	if !strings.Contains(as[0].Text, want) || !strings.Contains(as[0].Text, "machine "+short(a.id)) {
		t.Fatalf("%q lacks %q", as[0].Text, want)
	}
	var ws []Wait
	if err := b.m.view(context.Background(), room, func(v *roomView) error {
		for _, s := range v.streams {
			ws = append(ws, Wait{Room: room, Author: s.Author, Epoch: s.Epoch})
		}
		ws = append(ws, Wait{Room: room, Author: a.id, Epoch: "other"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for k := range b.m.datesAhead() {
		ws = append(ws, Wait{Room: room, Author: k.author, Epoch: k.epoch})
	}
	s := &Surface{r: b.r, m: b.m}
	if n, dated := s.Fetching(ws); n != 1 || len(dated) != 1 {
		t.Fatalf("%d being fetched, dated %q", n, dated)
	}

	*cb = cb.Add(2*day + time.Hour)
	if as := b.r.aheadAlerts(); len(as) != 0 {
		t.Fatalf("their date has come: %+v", as)
	}
}

func TestAClockThatDiffersFromMostMembersIsSaidUntilItIsSet(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a := newLNode(t, "a", clock)
	room := a.create("team")
	var peers []string
	for _, n := range []string{"b", "c", "d"} {
		id := newLNode(t, n, clock).id
		peers = append(peers, id)
		a.change(room, Change{Kind: core.EntryAdd, Target: id, Name: n})
	}
	hear := func(apart ...time.Duration) {
		for i, d := range apart {
			a.m.hearClock(peers[i], clock.Add(-d))
		}
	}
	hear(59 * time.Minute)
	if got := a.r.OwnClockText(); got != "" {
		t.Fatalf("under an hour: %q", got)
	}
	hear(49 * time.Hour)
	if got := a.r.OwnClockText(); !strings.HasPrefix(got, "the clock of this computer is 2d 1h ahead of the clock of ") || !strings.HasSuffix(got, "take what is sent now only in 1d 1h") {
		t.Fatalf("two days ahead of the only one: %q", got)
	}
	hear(49*time.Hour, 0)
	if got := a.r.OwnClockText(); got != "" {
		t.Fatalf("one of two is no majority: %q", got)
	}
	hear(49*time.Hour, 0, 50*time.Hour)
	if got := a.r.OwnClockText(); !strings.Contains(got, "of 2 of the 3 computers it heard from") {
		t.Fatalf("two of three: %q", got)
	}
	hear(-3*time.Hour, -4*time.Hour, 0)
	if got := a.r.OwnClockText(); !strings.Contains(got, "is 3h behind the clocks of 2 of the 3") {
		t.Fatalf("behind: %q", got)
	}
	*clock = clock.Add(-2 * time.Hour)
	if got := a.r.OwnClockText(); got != "" {
		t.Fatalf("the clock was set since: %q", got)
	}
}
