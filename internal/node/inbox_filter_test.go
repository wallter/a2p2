package node

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// D117: what an inbox read counts. Each test names its scenario and goes
// through Surface.Inbox.

// armOpts is arm with options: a waiting Inbox of agent, ended with the test.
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

// still fails the test when a is already answered.
func (a *armedInbox) still(t *testing.T) {
	t.Helper()
	select {
	case r := <-a.ch:
		t.Fatalf("the wait ended: %+v %v", r.v, r.err)
	default:
	}
}

func TestInboxAfterLeavesEarlierUnreadUntouchedForAReadAndAPeek(t *testing.T) {
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	m1 := e.send(SendInput{Agent: alice, Text: "one", To: []string{bob}})
	m2 := e.send(SendInput{Agent: alice, Text: "two", To: []string{bob}})
	m3 := e.send(SendInput{Agent: alice, Text: "three", To: []string{bob}})
	v := e.look(bob, InboxOpts{After: m1.ID})
	if len(v.Entries) != 2 || v.Entries[0].ID != m2.ID || v.Entries[1].ID != m3.ID {
		t.Fatalf("after m1: %+v", v.Entries)
	}
	// A read confirming what it showed leaves m1 unread.
	var reads []store.Read
	for _, x := range v.Entries {
		reads = append(reads, store.Read{Key: x.Key, Version: x.Version})
	}
	if _, err := e.s.Seen(context.Background(), bob, reads); err != nil {
		t.Fatal(err)
	}
	rest := e.inbox(bob)
	if len(rest) != 1 || rest[0].ID != m1.ID {
		t.Fatalf("still unread: %+v", rest)
	}
}

func TestInboxAfterDoesNotEndAWaitOnOldUnreadMail(t *testing.T) {
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	m1 := e.send(SendInput{Agent: alice, Text: "old", To: []string{bob}})
	a, _ := e.armOpts(bob, InboxOpts{After: m1.ID})
	a.still(t)
	m2 := e.send(SendInput{Agent: alice, Text: "new", To: []string{bob}})
	onlyEntry(t, a.result(t), m2.ID)
}

func TestInboxAfterAnUnknownMessageIsAnError(t *testing.T) {
	e := newSurf(t)
	bob := e.agent("bob")
	_, err := e.s.Inbox(context.Background(), bob, "", InboxOpts{After: strings.Repeat("ab", 16)})
	if err == nil || !strings.Contains(err.Error(), "not held") {
		t.Fatalf("err = %v", err)
	}
}

func TestInboxFromAndFirstFilterWhatCountsAndOrTogether(t *testing.T) {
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
	eq("from a machine that is not it", ids(InboxOpts{From: []string{"carol@ffffffff"}}))
	eq("first with colon", ids(InboxOpts{First: []string{"DONE:"}}), a1.ID, c2.ID)
	eq("first without colon, or", ids(InboxOpts{First: []string{"DONE", "BLOCKED"}}), a1.ID, c1.ID, c2.ID)
	eq("first is case sensitive", ids(InboxOpts{First: []string{"done"}}))
	eq("from and first are and", ids(InboxOpts{From: []string{"carol"}, First: []string{"DONE"}}), c2.ID)
	eq("from or from", ids(InboxOpts{From: []string{"carol", "alice"}, First: []string{"BLOCKED"}}), c1.ID)
}

func TestAWaitDoesNotEndOnAMessageTheFiltersReject(t *testing.T) {
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	a, _ := e.armOpts(bob, InboxOpts{First: []string{"DONE:"}, From: []string{"alice"}})
	e.send(SendInput{Agent: alice, Text: "working on it", To: []string{bob}})
	e.waiterAfter(bob, a.x) // it looked again and waits on
	a.still(t)
	m := e.send(SendInput{Agent: alice, Text: "DONE: it", To: []string{bob}})
	onlyEntry(t, a.result(t), m.ID)
	// The rejected message stays unread.
	if es := e.inbox(bob); len(es) != 2 {
		t.Fatalf("unread: %+v", es)
	}
}

func TestThreadWaitEndsOnAReplyAddressedToAnotherAgent(t *testing.T) {
	e := newSurf(t)
	alice, bob, carol := e.agent("alice"), e.agent("bob"), e.agent("carol")
	root := e.send(SendInput{Agent: bob, Text: "start"})
	a, _ := e.armOpts(bob, InboxOpts{Thread: root.ID})
	a.still(t)
	e.send(SendInput{Agent: alice, Text: "reply", ReplyTo: root.ID, To: []string{carol}})
	r := <-a.ch
	if r.err != nil || !r.v.ThreadNew || len(r.v.Entries) != 0 {
		t.Fatalf("%+v %v", r.v, r.err)
	}
}

func TestThreadWaitEndsOnOtherUnreadMail(t *testing.T) {
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	root := e.send(SendInput{Agent: bob, Text: "start"})
	a, _ := e.armOpts(bob, InboxOpts{Thread: root.ID})
	m := e.send(SendInput{Agent: alice, Text: "other", To: []string{bob}})
	r := <-a.ch
	if r.err != nil || r.v.ThreadNew {
		t.Fatalf("%+v %v", r.v, r.err)
	}
	onlyEntry(t, r.v.Entries, m.ID)
	// The mail was only counted: it is still unread and kept no receipt.
	if es := e.inbox(bob); len(es) != 1 {
		t.Fatalf("unread: %+v", es)
	}
}

func TestThreadWaitIgnoresTheAgentsOwnReplyAndTimesOut(t *testing.T) {
	e := newSurf(t)
	bob := e.agent("bob")
	root := e.send(SendInput{Agent: bob, Text: "start"})
	a, _ := e.armOpts(bob, InboxOpts{Thread: root.ID, Wait: 300 * time.Millisecond})
	e.send(SendInput{Agent: bob, Text: "my own", ReplyTo: root.ID})
	r := <-a.ch
	if r.err != nil || r.v.ThreadNew || len(r.v.Entries) != 0 {
		t.Fatalf("%+v %v", r.v, r.err)
	}
}

func TestThreadWaitAfterCountsAReplyHeldAlready(t *testing.T) {
	e := newSurf(t)
	alice, bob, carol := e.agent("alice"), e.agent("bob"), e.agent("carol")
	root := e.send(SendInput{Agent: bob, Text: "start"})
	r1 := e.send(SendInput{Agent: alice, Text: "r1", ReplyTo: root.ID, To: []string{carol}})
	e.send(SendInput{Agent: alice, Text: "r2", ReplyTo: root.ID, To: []string{carol}})
	if v := e.look(bob, InboxOpts{Thread: root.ID}); v.ThreadNew {
		t.Fatalf("without after, what is held is not new: %+v", v)
	}
	if v := e.look(bob, InboxOpts{Thread: root.ID, After: r1.ID}); !v.ThreadNew {
		t.Fatalf("after r1, r2 is new: %+v", v)
	}
}

func TestListeningIsOnWhileAnInboxWaitIsOpenAndOffAfterItIsCancelled(t *testing.T) {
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
	// Two waits count twice, and a wait that ends with mail ends listening.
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
	if err := e.s.ReportAgentStatus(context.Background(), StatusReport{Agent: "bob", State: StateWaiting}); err != nil {
		t.Fatal(err)
	}
	for _, v := range e.s.AgentStatuses(false) {
		if v.Agent == "bob" && !v.Listening {
			t.Fatal("the board does not show bob listening")
		}
	}
}

func TestThreadWaitKeepsItsBaselineAcrossCallsWithTheHeadOfTheFirstAnswer(t *testing.T) {
	e := newSurf(t)
	alice, bob, carol := e.agent("alice"), e.agent("bob"), e.agent("carol")
	root := e.send(SendInput{Agent: bob, Text: "start"})
	first := e.look(bob, InboxOpts{Thread: root.ID})
	if first.ThreadNew || first.ThreadHead != root.ID {
		t.Fatalf("%+v", first)
	}
	// A reply lands between two calls of one long wait.
	reply := e.send(SendInput{Agent: alice, Text: "late", ReplyTo: root.ID, To: []string{carol}})
	if v := e.look(bob, InboxOpts{Thread: root.ID}); v.ThreadNew {
		t.Fatalf("a call without the baseline starts afresh: %+v", v)
	}
	v := e.look(bob, InboxOpts{Thread: root.ID, ThreadAfter: first.ThreadHead})
	if !v.ThreadNew || v.ThreadHead != reply.ID {
		t.Fatalf("%+v", v)
	}
}
