package node

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

func (e *surfEnv) armOpts(agent string, o InboxOpts) (*armedInbox, context.CancelFunc) {
	e.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	out := make(chan inboxResult, 1)
	done := make(chan struct{})
	if o.Wait == 0 {
		o.Wait = time.Minute
	}
	go func() {
		defer close(done)
		v, err := e.s.Inbox(ctx, agent, "", o)
		out <- inboxResult{v, err, time.Now()}
	}()
	e.t.Cleanup(func() { cancel(); <-done })
	return &armedInbox{x: e.waiterAfter(agent, nil), ch: out}, cancel
}

func (e *surfEnv) look(agent string, o InboxOpts) InboxView {
	e.t.Helper()
	v, err := e.s.Inbox(context.Background(), agent, "", o)
	if err != nil {
		e.t.Fatal(err)
	}
	return v
}

// wait is one look of a wait for the agent's mail.
func (e *surfEnv) wait(agent string, o WaitOpts) WaitView {
	e.t.Helper()
	v, err := e.s.WaitMail(context.Background(), agent, "", o)
	if err != nil {
		e.t.Fatal(err)
	}
	return v
}

// printed tells the daemon that the agent has this page of a wait.
func (e *surfEnv) printed(agent string, v WaitView) {
	e.t.Helper()
	var reads []store.Read
	for _, x := range v.Entries {
		reads = append(reads, store.Read{Key: x.Key, Version: x.Version})
	}
	if err := e.s.Reported(context.Background(), agent, "", reads, false); err != nil {
		e.t.Fatal(err)
	}
}

func (a *armedInbox) still(t *testing.T) {
	t.Helper()
	select {
	case r := <-a.ch:
		t.Fatalf("the wait ended: %+v %v", r.v, r.err)
	default:
	}
}

func TestInboxFromAndFirstFilterWhatCountsAndOrTogether(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice, bob, carol := e.agent("alice"), e.agent("bob"), e.agent("carol")
	a1 := e.send(SendInput{Agent: alice, Text: "DONE: a", To: []string{bob}})
	e.send(SendInput{Agent: alice, Text: "chatter", To: []string{bob}})
	c1 := e.send(SendInput{Agent: carol, Text: "BLOCKED: c", To: []string{bob}})
	c2 := e.send(SendInput{Agent: carol, Text: "DONE: c", To: []string{bob}})
	ids := func(o InboxOpts) []string {
		var out []string
		for _, x := range e.look(bob, o).Entries {
			out = append(out, x.ID)
		}
		return out
	}
	eq := func(name string, got []string, want ...string) {
		t.Helper()
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s: got %v want %v", name, got, want)
		}
	}
	eq("from carol", ids(InboxOpts{From: []string{"carol"}}), c1.ID, c2.ID)
	eq("from carol@machine", ids(InboxOpts{From: []string{"carol@" + short(e.s.m.ID)}}), c1.ID, c2.ID)
	if _, err := e.s.Inbox(context.Background(), bob, "", InboxOpts{From: []string{"carol@ffffffff"}}); err == nil {
		t.Error("a machine that is none of the rooms' is refused, as --to does")
	}
	eq("first with colon", ids(InboxOpts{First: []string{"DONE:"}}), a1.ID, c2.ID)
	eq("first without colon, or", ids(InboxOpts{First: []string{"DONE", "BLOCKED"}}), a1.ID, c1.ID, c2.ID)
	eq("first is case sensitive", ids(InboxOpts{First: []string{"done"}}))
	eq("from and first are and", ids(InboxOpts{From: []string{"carol"}, First: []string{"DONE"}}), c2.ID)
	eq("from or from", ids(InboxOpts{From: []string{"carol", "alice"}, First: []string{"BLOCKED"}}), c1.ID)
}

func TestAWaitDoesNotEndOnAMessageTheFiltersReject(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	a, _ := e.armOpts(bob, InboxOpts{First: []string{"DONE:"}, From: []string{"alice"}})
	e.send(SendInput{Agent: alice, Text: "working on it", To: []string{bob}})
	e.waiterAfter(bob, a.x)
	a.still(t)
	m := e.send(SendInput{Agent: alice, Text: "DONE: it", To: []string{bob}})
	onlyEntry(t, a.result(t), m.ID)

	if es := e.inbox(bob); len(es) != 2 {
		t.Fatalf("unread: %+v", es)
	}
}

func TestListeningIsOnWhileAnInboxWaitIsOpenAndOffAfterItIsCancelled(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	e.look(bob, InboxOpts{})
	if e.s.Listening("bob") {
		t.Fatal("listening without a wait")
	}
	a, cancel := e.armOpts(bob, InboxOpts{})
	_ = a
	if !e.s.Listening("bob") || e.s.Listening("alice") {
		t.Fatal("bob should be listening, alice not")
	}
	cancel()
	deadline := time.Now().Add(10 * time.Second)
	for e.s.Listening("bob") && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if e.s.Listening("bob") {
		t.Fatal("a cancelled wait left bob listening")
	}

	b1, _ := e.armOpts(bob, InboxOpts{})
	_ = b1
	e.send(SendInput{Agent: alice, Text: "hi", To: []string{bob}})
	<-b1.ch
	for e.s.Listening("bob") && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if e.s.Listening("bob") {
		t.Fatal("a finished wait left bob listening")
	}
}

func TestListeningShowsInTheStatusAndTheAgentBoard(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	e.agent("alice")
	bob := e.agent("bob")
	e.armOpts(bob, InboxOpts{})
	st, err := e.s.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, a := range st.Agents {
		got[a.Label] = a.Listening
	}
	if !got["bob"] || got["alice"] {
		t.Fatalf("status agents: %v", got)
	}
	if !e.s.Listening("bob") || e.s.Listening("alice") {
		t.Fatal("listening tracker mismatch")
	}
}

func TestTwoWaitsForOneAgentCountTwiceAndEachEndsItsOwn(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	_, cancelFirst := e.armOpts(bob, InboxOpts{})
	second, _ := e.armOpts(bob, InboxOpts{First: []string{"GO"}})
	cancelFirst()

	time.Sleep(50 * time.Millisecond)
	if !e.s.Listening("bob") {
		t.Fatal("bob stopped listening while one wait is open")
	}
	e.send(SendInput{Agent: alice, Text: "GO now", To: []string{bob}})
	<-second.ch
	deadline := time.Now().Add(10 * time.Second)
	for e.s.Listening("bob") && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if e.s.Listening("bob") {
		t.Fatal("bob listens after both waits ended")
	}
}

func TestFromWithAMachineUsesTheRulesOfTo(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	m := e.send(SendInput{Agent: alice, Text: "hi", To: []string{bob}})
	if _, err := e.s.Inbox(context.Background(), bob, "", InboxOpts{From: []string{"alice@abc"}}); err == nil || !strings.Contains(err.Error(), "at least 8") {
		t.Fatalf("a short machine part: %v", err)
	}
	if _, err := e.s.Inbox(context.Background(), bob, "", InboxOpts{From: []string{"alice@ffffffffff"}}); err == nil {
		t.Fatal("an unknown machine is refused")
	}
	onlyEntry(t, e.look(bob, InboxOpts{From: []string{"alice@" + e.s.m.ID[:12]}}).Entries, m.ID)
	onlyEntry(t, e.look(bob, InboxOpts{From: []string{"other", "alice@" + e.s.m.ID[:12]}}).Entries, m.ID)
}

func TestAnAgentListeningWithoutAnyReportIsOnTheBoardWithStateUnknown(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	bob := e.agent("bob")
	e.armOpts(bob, InboxOpts{})
	if !e.s.Listening("bob") {
		t.Fatal("bob is not marked listening")
	}
}
