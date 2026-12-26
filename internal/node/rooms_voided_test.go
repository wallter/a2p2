package node

import (
	"context"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func shrinkAdmitted(t *testing.T) (a *lnode, room, msg string) {
	t.Helper()
	a, b, room := twoAdmins(t)
	a.register("alice")
	c := newLNode(t, "c", a.clock)
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "sea", History: true})
	c.pin(room, a)
	c.pull(room, a)
	c.register("carol")
	msg = c.send(room, "carol", "from c")
	for _, r := range c.records(room) {
		a.take(r)
	}
	es := a.inbox(room, "alice")
	if len(es) != 1 {
		t.Fatalf("inbox: %+v", es)
	}
	if res, err := a.m.Seen(context.Background(), room, "alice", []store.Read{{Key: es[0].Key, Version: es[0].Version}}); err != nil || !res[0].Confirmed {
		t.Fatalf("seen: %+v %v", res, err)
	}
	removeConcurrentMember(t, a, b, c, room)
	return a, room, msg
}

func removeConcurrentMember(t *testing.T, a, b, c *lnode, room string) {
	t.Helper()
	a.change(room, Change{Kind: core.EntryRemove, Target: c.id})
	b.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "sea"})
	b.change(room, Change{Kind: core.EntryRemove, Target: c.id})
	a.pull(room, b)
	wantNodes(t, "admitted", a.state(room).Admitted, a.id, b.id)
}

func TestSurfaceThreadKeepsHiddenReplyDistinctFromMissing(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a, b, room := twoAdmins(t)
	a.register("alice")
	c := newLNode(t, "c", a.clock)
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "sea", History: true})
	root := a.send(room, "alice", "question")
	c.pin(room, a)
	c.pull(room, a)
	c.register("carol")
	for _, r := range a.records(room) {
		c.take(r)
	}
	c.tick()
	reply, err := c.m.Send(ctx, Draft{Room: room, Agent: "carol", Text: "answer", ReplyTo: root})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range c.records(room) {
		if r.ID() == reply.ID {
			a.take(r)
		}
	}
	s, err := OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	me := "alice@" + short(a.id)
	if got, err := s.Thread(ctx, me, reply.ID, ""); err != nil || len(got) != 1 || got[0].ID != reply.ID {
		t.Fatalf("before removal: %v %v", ids(got), err)
	}
	removeConcurrentMember(t, a, b, c, room)
	if got, err := s.Thread(ctx, me, reply.ID, ""); err != nil || len(got) != 0 {
		t.Fatalf("hidden reply: %v %v", ids(got), err)
	}
	if got, err := s.Thread(ctx, me, root, ""); err != nil || len(got) != 1 || got[0].ID != root {
		t.Fatalf("visible root: %v %v", ids(got), err)
	}
}

func TestVoidedAuthorsTextLeavesBranchAndItsReadersAreTold(t *testing.T) {
	t.Parallel()
	a, room, msg := shrinkAdmitted(t)
	if br, err := a.m.Branch(context.Background(), room, msg); err != nil || len(br) != 0 {
		t.Fatalf("branch: %+v %v", br, err)
	}
	es := a.inbox(room, "alice")
	if len(es) != 1 || es[0].Kind != EntryVoided || es[0].ID != msg || es[0].Text != "" {
		t.Fatalf("voided notice: %+v", es)
	}
	if res, err := a.m.Seen(context.Background(), room, "alice", []store.Read{{Key: es[0].Key}}); err != nil || !res[0].Confirmed {
		t.Fatalf("confirm notice: %+v %v", res, err)
	}
	if es := a.inbox(room, "alice"); len(es) != 0 {
		t.Fatalf("after confirming: %+v", es)
	}
	if h, ok := a.held(room, msg); !ok || h.Reason != store.ReasonLive {
		t.Fatalf("record: %+v %v", h, ok)
	}
}

func TestAVoidedNoticeIsConfirmedThroughTheSurface(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, room, msg := shrinkAdmitted(t)
	s, err := OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	es := a.inbox(room, "alice")
	if len(es) != 1 || es[0].Kind != EntryVoided || es[0].ID != msg {
		t.Fatalf("inbox: %+v, want one voided notice of %s", es, msg)
	}

	me := "alice@" + short(a.id)
	for _, key := range []string{"v:" + msg, "x:" + msg} {
		if got, err := s.Thread(ctx, me, key, ""); err != nil || len(got) != 0 {
			t.Errorf("thread %s: %+v %v, want nothing of a removed author", key, got, err)
		}
		_, _ = s.Trace(ctx, key)
		_, _ = s.Ack(ctx, me, key, "")
		_, _ = s.Send(ctx, SendInput{Agent: me, Text: "x", ReplyTo: key})
	}
	res, err := s.Seen(ctx, me, []store.Read{{Key: es[0].Key, Version: es[0].Version}})
	if err != nil || !res[0].Confirmed {
		t.Fatalf("seen: %+v %v", res, err)
	}
	if es := a.inbox(room, "alice"); len(es) != 0 {
		t.Fatalf("told again: %+v", es)
	}
}
