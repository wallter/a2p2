package node

import (
	"context"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

func TestAFetchIsNeverSentToAMemberThatMayNotReadTheMessage(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b", "c")
	a, b, c := ns[0], ns[1], ns[2]
	room := fileRoom(t, a, b)
	msg, res := a.sendFiles(room, "alice", "before c", writeSource(t, "x.txt", "for b only"))
	sha := res.Files[0].SHA384
	b.pullAll(room, a)
	b.tickFiles()
	if !listHere(t, b, room, msg) {
		t.Fatal("b has no list")
	}
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "c"})
	c.pin(room, a.lnode)
	c.pull(room, a.lnode)
	b.pullAll(room, a)
	if st, err := b.r.State(room); err != nil || len(st.Members) != 3 {
		t.Fatalf("b's view of the room: %+v %v", st, err)
	}
	entryOf(t, b.inbox(room, "agent-b"), msg)
	a.net.down[a.id] = true
	r, err := b.fetch(room, "agent-b", sha)
	if err != nil {
		t.Fatal(err)
	}
	b.fn.mu.Lock()
	asked := append([][3]string(nil), b.fn.asked...)
	b.fn.mu.Unlock()
	for _, q := range asked {
		if q[1] == c.id {
			t.Fatalf("a request for %s reached c, which may not read the message", q[2])
		}
	}

	if r.State != FetchComing && r.State != FetchUnavailable {
		t.Fatalf("fetch %+v", r)
	}
}

func TestAWantPastItsLifeIsNotAdvertisedBeforeTheSweep(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	a.net.noInbound[a.id] = true
	room := fileRoom(t, a, b)
	msg, _ := a.sendFiles(room, "alice", "from behind a wall", writeSource(t, "w.txt", "uploaded bytes"))
	a.pullAll(room, b)
	b.tickFiles()
	ctx := context.Background()
	if ws := b.f.wantsFor(ctx, room, a.id, 1<<20); len(ws) != 1 || ws[0].M != msg {
		t.Fatalf("a live want: %+v", ws)
	}
	*b.clock = b.clock.Add(core.WantLife + time.Minute)
	if ws := b.f.wantsFor(ctx, room, a.id, 1<<20); len(ws) != 0 {
		t.Fatalf("a want past its life was advertised: %+v", ws)
	}
}

func TestTheSenderOfAWithdrawnMessageIsAnsweredGone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	msg, res := a.sendFiles(room, "alice", "with a file", writeSource(t, "x.txt", "withdraw me"))
	sha := res.Files[0].SHA384

	if r, err := a.fetch(room, "alice", sha); err != nil || r.State != FetchHere {
		t.Fatalf("before the withdraw: %+v %v", r, err)
	}
	a.tick()
	if _, err := a.m.Withdraw(ctx, room, "alice", msg); err != nil {
		t.Fatal(err)
	}
	a.tick()

	g, err := a.f.Fetch(ctx, FetchOpts{Agent: "alice", Room: room, SHA384: sha, Message: msg})
	if err != nil || g.State != FetchGone || g.Reason != "withdrawn" {
		t.Fatalf("after the withdraw: %+v %v", g, err)
	}
}
