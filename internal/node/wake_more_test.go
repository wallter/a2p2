package node

import (
	"context"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func TestAReceiptThatRestoresVisibilityWakesTheAgentsOtherSession(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	ctx := context.Background()
	alice, bob := e.agent("alice"), e.agent("bob")
	e.level(bob, "", store.LevelAll)
	label, _ := e.s.label(bob)
	e.send(SendInput{Agent: bob, Text: "takes part"})
	m := e.send(SendInput{Agent: alice, Text: "room-wide"})
	a, err := e.s.m.Inbox(ctx, m.Room, label)
	if err != nil || len(a.Entries) != 1 {
		t.Fatalf("session A: %+v %v", a, err)
	}
	e.level(bob, "", store.LevelNone)
	b := e.arm(bob, "")
	if err := e.s.m.Showed(ctx, m.Room, label, a.Entries, true); err != nil {
		t.Fatal(err)
	}
	if !b.woken() {
		t.Fatal("session A's receipt did not wake session B")
	}
	onlyEntry(t, b.result(t), m.ID)

	carol := e.agent("carol")
	clabel, _ := e.s.label(carol)
	n := e.send(SendInput{Agent: alice, Text: "@everyone second"})
	c, err := e.s.m.Inbox(ctx, n.Room, clabel)
	if err != nil {
		t.Fatal(err)
	}
	e.read(bob)
	b = e.arm(bob, "")
	if err := e.s.m.Showed(ctx, n.Room, clabel, c.Entries, true); err != nil {
		t.Fatal(err)
	}
	if b.woken() {
		t.Fatal("carol's receipt woke bob")
	}
}

func fileWaiter(n *fnode, agent, room string) *inboxWaiter {
	x := n.r.m.wakes.waitInbox(agent, room)
	n.r.m.wakes.setLevels(x, map[string]string{room: store.LevelAll})
	return x
}

func TestADeclinedOrExpiredSendWithFilesWakesTheWaitingInbox(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a := ns[0]
	room := fileRoom(t, a, ns[1])
	ctx := context.Background()
	stage := func(text string) FileSendResult {
		res, err := a.f.RequestSend(ctx, FileSend{Draft: Draft{Room: room, Agent: "alice", Text: text},
			Files: []string{writeSource(t, "x.txt", text)}})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	res := stage("declined")
	x := fileWaiter(a, "alice", room)
	if c, err := a.f.declineSend(ctx, res.Request); err != nil || c.State != store.RequestDeclined {
		t.Fatalf("decline: %+v %v", c, err)
	}
	if !isClosed(x) {
		t.Fatal("a declined send with files did not wake its writer's waiting inbox")
	}
	a.r.m.wakes.doneInbox(x)
	res = stage("too late")
	*a.clock = a.clock.Add(core.StagingLife + time.Minute)
	x = fileWaiter(a, "alice", room)
	if c, err := a.f.ApproveSend(ctx, res.Request, res.Terms); err != nil || c.State != store.RequestDeclined {
		t.Fatalf("late approval: %+v %v", c, err)
	}
	if !isClosed(x) {
		t.Fatal("an approval that declined an expired send did not wake its writer's waiting inbox")
	}
	a.r.m.wakes.doneInbox(x)
}

func TestASweepThatDecidesAStagedSendWakesTheWaitingInbox(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a := ns[0]
	room := fileRoom(t, a, ns[1])
	ctx := context.Background()
	res, err := a.f.RequestSend(ctx, FileSend{Draft: Draft{Room: room, Agent: "alice", Text: "never confirmed"},
		Files: []string{writeSource(t, "x.txt", "staged")}})
	if err != nil {
		t.Fatal(err)
	}
	x := fileWaiter(a, "alice", room)
	if err := a.f.SweepAll(ctx); err != nil {
		t.Fatal(err)
	}
	if isClosed(x) {
		t.Fatal("a sweep that changed nothing woke the waiting inbox")
	}
	*a.clock = a.clock.Add(core.StagingLife + time.Minute)
	a.f.sweepRoom(ctx, room)
	if !isClosed(x) {
		t.Fatal("a sweep that declined an expired send did not wake the waiting inbox")
	}
	a.r.m.wakes.doneInbox(x)
	if q, err := a.st.GetRequest(ctx, res.Request); err != nil || q.State != store.RequestDeclined {
		t.Fatalf("request after the sweep: %+v %v", q, err)
	}
}

func TestARoomSetAsideAtRunTimeWakesItsWaitingInboxes(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	ctx := context.Background()
	bob := e.agent("bob")
	team, err := e.s.CreateRoom(ctx, "team")
	if err != nil {
		t.Fatal(err)
	}
	b := e.arm(bob, team.ID)
	r := e.s.r
	r.mu.Lock()
	rl := r.rooms[team.ID]
	for id, row := range rl.state {
		row.State = "not a state"
		rl.state[id] = row
		break
	}
	r.restore(rl)
	r.mu.Unlock()
	if !b.woken() {
		t.Fatal("a room set aside at run time did not wake its waiting inbox")
	}
	if !r.isQuarantined(team.ID) {
		t.Fatal("the room was not set aside")
	}
}

func TestRepeatedListingsKeepFilteredWaitAsleep(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	a, b := e.agent("alice"), e.agent("bob")
	m := e.send(SendInput{Agent: a, Text: "progress", To: []string{b}})
	onlyEntry(t, e.inbox(b), m.ID)
	waiting, _ := e.armOpts(b, InboxOpts{First: []string{"ready"}})
	before := e.st.InboxChanges()
	onlyEntry(t, e.inbox(b), m.ID)
	if waiting.woken() || e.st.InboxChanges() != before {
		t.Fatal("repeat receipt invalidated a filtered wait")
	}
	if _, err := e.s.Thread(t.Context(), b, m.ID, ""); err != nil {
		t.Fatal(err)
	}
	if waiting.woken() || e.st.InboxChanges() != before {
		t.Fatal("thread text mark invalidated a filtered wait")
	}
	next := e.send(SendInput{Agent: a, Text: "ready now", To: []string{b}})
	onlyEntry(t, waiting.result(t), next.ID)
}

func TestRoomSubscriptionPairsTheWakeWithItsChangeCounter(t *testing.T) {
	t.Parallel()
	var w roomWakes
	for i := range uint64(1000) {
		done := make(chan struct{})
		go func() {
			w.touch("room")
			close(done)
		}()
		wake, seq := w.sub("room")
		<-done
		select {
		case <-wake:
			if seq != i {
				t.Fatalf("closed channel at %d carries count %d", i, seq)
			}
		default:
			if seq != i+1 {
				t.Fatalf("open channel after %d carries count %d", i+1, seq)
			}
		}
	}
}
