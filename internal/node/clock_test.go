package node

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

const day = 24 * time.Hour

// ranFor makes a node's clock one that can be wrong: only pass lets time pass.
type ranFor struct {
	n    *lnode
	time time.Duration
}

func withRunning(n *lnode) *ranFor {
	r := &ranFor{n: n}
	n.running = func() time.Duration { return r.time }
	n.restart()
	return r
}

func (r *ranFor) pass(d time.Duration) {
	r.time += d
	*r.n.clock = r.n.clock.Add(d)
}

func (r *ranFor) prune() {
	r.n.t.Helper()
	if err := r.n.m.Prune(context.Background()); err != nil {
		r.n.t.Fatal(err)
	}
}

func (n *lnode) kept(room, id string) (reason string, body bool) {
	n.t.Helper()
	if err := n.st.View(context.Background(), func(rd *store.Reader) error {
		h, _, err := rd.Record(room, id)
		if err == nil && h.Record != nil {
			reason, body = h.Reason, h.Record.Body() != nil
		}
		return err
	}); err != nil {
		n.t.Fatal(err)
	}
	return reason, body
}

func (n *lnode) wantText(room, id, when string) {
	n.t.Helper()
	if why, body := n.kept(room, id); why != store.ReasonLive || !body {
		n.t.Fatalf("%s: the text is %s, kept %v", when, why, body)
	}
}

func TestAClockThatIsWrongForAWhileDeletesNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ca, cb := lclock(), lclock()
	net := newMemNet()
	fn := newMemFiles(net)
	a := newFNode(t, net, fn, "a", ca)
	bl := newLNode(t, "b", cb)
	ran := withRunning(bl)
	b := &fnode{pnode: newPNode(t, net, "b", bl), fn: fn}
	b.attachFiles()
	room := fileRoom(t, a, b)
	b.register("bob")
	first, _ := b.sendFiles(room, "bob", "mine, with a file", writeSource(t, "x.txt", "the only copy"))
	key := &store.ClientRef{Agent: "bob", Ref: "k", Digest: "d"}
	if _, err := b.m.Send(ctx, Draft{Room: room, Agent: "bob", Text: "keyed", Key: key}); err != nil {
		t.Fatal(err)
	}
	if err := b.st.NameSession(ctx, "claude:1", "bob", *cb); err != nil {
		t.Fatal(err)
	}
	theirs := a.lnode.send(room, "alice", "two minutes old")
	b.pullAll(room, a)

	right := *cb
	*cb = right.Add(40 * day)
	if es := b.inbox(room, "bob"); len(es) != 0 {
		t.Fatalf("read with the wrong clock: %+v", es)
	}
	late := a.lnode.send(room, "alice", "arrives while the clock is wrong")
	b.pullAll(room, a)
	for range 5 {
		ran.pass(time.Hour)
		ran.prune()
		b.tickFiles()
	}
	*cb = right.Add(ran.time)
	ran.prune()
	b.tickFiles()
	for _, id := range []string{first, theirs, late} {
		b.wantText(room, id, "the clock is right again")
	}
	var file core.FileRef
	if err := b.st.View(ctx, func(rd *store.Reader) error {
		items, err := rd.FileItems(room, first)
		if len(items) == 1 {
			file = items[0]
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(b.st.FileRoot() + "/blobs/" + room + "/" + file.SHA384); err != nil || file.SHA384 == "" {
		t.Fatalf("the file: %v", err)
	}
	if s, err := b.m.Send(ctx, Draft{Room: room, Agent: "bob", Text: "keyed", Key: key}); err != nil || !s.Already {
		t.Fatalf("the key of a send was forgotten: %+v %v", s, err)
	}
	if name, _, err := b.st.SessionName(ctx, "claude:1", *cb); err != nil || name != "bob" {
		t.Fatalf("the session's name: %q %v", name, err)
	}
}

func TestAComputerThatWasOffForWeeksDeletesOldTextADayLater(t *testing.T) {
	t.Parallel()
	clock := lclock()
	n := newLNode(t, "a", clock)
	ran := withRunning(n)
	room := n.create("team")
	n.register("alice")
	old := n.send(room, "alice", "old")
	ran.prune()

	*clock = clock.Add(40 * day)
	for i := range 3 { // it runs eight hours a day, and is off for the rest
		ran.time = 0
		n.restart()
		for range 9 {
			ran.prune()
			n.wantText(room, old, "before it has run for a day")
			if i == 2 && ran.time == 7*time.Hour {
				break
			}
			if ran.time < 8*time.Hour {
				ran.pass(time.Hour)
			}
		}
		if i < 2 {
			*clock = clock.Add(16 * time.Hour)
		}
	}
	ran.pass(2 * time.Hour)
	ran.prune()
	if why, body := n.kept(room, old); why != store.ReasonExpired || body {
		t.Fatalf("after a day: %s, kept %v", why, body)
	}
}

func TestAClockThatStartsFarBehindAndIsSetRightIsNoJump(t *testing.T) {
	t.Parallel()
	clock := lclock()
	n := newLNode(t, "a", clock)
	ran := withRunning(n)
	room := n.create("team")
	n.register("alice")
	old := n.send(room, "alice", "old")
	for range 29 * 8 {
		ran.pass(3 * time.Hour)
		ran.prune()
	}
	right := *clock
	*clock = time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC) // a board without a battery
	ran.time = 0
	n.restart()
	ran.prune()
	ran.pass(time.Minute)
	*clock = right.Add(20 * time.Hour)
	ran.prune()
	n.wantText(room, old, "at 30 days less four hours")
	ran.pass(5 * time.Hour)
	ran.prune()
	if why, _ := n.kept(room, old); why != store.ReasonExpired {
		t.Fatalf("a clock set right was taken for a jump: %s", why)
	}
}

func TestAMachineThatRunsOnIsNeverInDoubt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := NewMachine(nil, newTestKey(), MachineOpts{})
		for range 60 {
			time.Sleep(day)
			if now := time.Now(); !m.SteadyTime().Equal(now) {
				t.Fatalf("%s, want %s", m.SteadyTime(), now)
			}
		}
	})
}

func TestTheMarkOfTheClockIsWrittenEightTimesADayAndSignalsNothing(t *testing.T) {
	t.Parallel()
	n := newLNode(t, "a", lclock())
	ran := withRunning(n)
	ran.prune()
	db, err := sql.Open("sqlite", store.FileURI(n.path)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	version, changes, wrote := dataVersion(t, db), n.st.Changes(), 0
	for range 24 * 4 {
		ran.pass(15 * time.Minute)
		ran.prune()
		if v := dataVersion(t, db); v != version {
			version = v
			wrote++
		}
	}
	if wrote != 8 || n.st.Changes() != changes {
		t.Fatalf("%d writes in a day, %d changes signalled", wrote, n.st.Changes()-changes)
	}
}

func TestAWaitForOneJumpOfTheClockIsNoWaitForALargerOne(t *testing.T) {
	t.Parallel()
	for name, first := range map[string]time.Duration{"behind first": -2 * day, "ahead first": 2 * day} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			clock := lclock()
			n := newLNode(t, "a", clock)
			ran := withRunning(n)
			room := n.create("team")
			n.register("alice")
			ran.prune()
			id := n.send(room, "alice", "some days old")
			hours := func(k int) {
				for range k {
					ran.pass(time.Hour)
					ran.prune()
					n.wantText(room, id, "while the clock is wrong")
				}
			}
			ran.pass(5 * day)
			ran.prune()
			*clock = clock.Add(first)
			ran.prune()
			hours(23)
			*clock = clock.Add(400 * day)
			ran.prune()
			hours(23)
			*clock = clock.Add(-400*day - first)
			ran.prune()
			n.wantText(room, id, "the clock is right again")
		})
	}
}

func TestAComputerThatStartsOftenGetsOnWithItsWait(t *testing.T) {
	t.Parallel()
	clock := lclock()
	n := newLNode(t, "a", clock)
	ran := withRunning(n)
	room := n.create("team")
	n.register("alice")
	old := n.send(room, "alice", "old")
	ran.prune()
	*clock = clock.Add(40 * day)
	for range 50 { // half an hour at a time
		ran.prune()
		n.wantText(room, old, "before it has run for a day")
		ran.pass(29 * time.Minute)
		n.m.KeepClock(t.Context())
		ran.time = 0
		n.restart()
	}
	ran.prune()
	if why, _ := n.kept(room, old); why != store.ReasonExpired {
		t.Fatalf("after 24 hours in pieces: %s", why)
	}
}
