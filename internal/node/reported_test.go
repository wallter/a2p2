package node

import (
	"strings"
	"testing"
	"time"
)

// D118: the mark of a2p2 wait.

func TestWaitMarkFiresOnceOnOldMailThenOnlyOnNewerAndMarksNothingSeen(t *testing.T) {
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	m1 := e.send(SendInput{Agent: alice, Text: "one", To: []string{bob}})
	m2 := e.send(SendInput{Agent: alice, Text: "two", To: []string{bob}})
	v := e.look(bob, InboxOpts{Mark: true})
	if len(v.Entries) != 2 || v.Newest == nil || v.Newest.ID != m2.ID {
		t.Fatalf("first wait: %+v newest %+v", v.Entries, v.Newest)
	}
	// The same unread mail does not fire again.
	if v := e.look(bob, InboxOpts{Mark: true}); len(v.Entries) != 0 || v.Newest != nil {
		t.Fatalf("re-armed wait saw old mail: %+v", v.Entries)
	}
	// A waiting call fires on newer mail only.
	a, _ := e.armOpts(bob, InboxOpts{Mark: true})
	a.still(t)
	m3 := e.send(SendInput{Agent: alice, Text: "three", To: []string{bob}})
	r := <-a.ch
	if r.err != nil || len(r.v.Entries) != 1 || r.v.Newest == nil || r.v.Newest.ID != m3.ID {
		t.Fatalf("newer mail: %+v %v", r.v.Entries, r.err)
	}
	// Nothing was marked seen: a plain read still shows all three.
	if got := e.inbox(bob); len(got) != 3 || got[0].ID != m1.ID {
		t.Fatalf("unread after waits: %d", len(got))
	}
}

func TestWaitMarkFiltersAndKeepsAMarkPerFilter(t *testing.T) {
	e := newSurf(t)
	alice, bob, carol := e.agent("alice"), e.agent("bob"), e.agent("carol")
	e.send(SendInput{Agent: alice, Text: "DONE: a", To: []string{bob}})
	e.send(SendInput{Agent: carol, Text: "hello", To: []string{bob}})
	v := e.look(bob, InboxOpts{Mark: true, From: []string{"alice"}})
	if len(v.Entries) != 1 || !strings.HasPrefix(v.Entries[0].From, "alice") {
		t.Fatalf("from alice: %+v", v.Entries)
	}
	// Another filter has its own mark: carol's mail is still new to it.
	if v := e.look(bob, InboxOpts{Mark: true, From: []string{"carol"}}); len(v.Entries) != 1 {
		t.Fatalf("from carol: %+v", v.Entries)
	}
	if v := e.look(bob, InboxOpts{Mark: true, First: []string{"BLOCKED"}}); len(v.Entries) != 0 {
		t.Fatalf("first BLOCKED: %+v", v.Entries)
	}
	if v := e.look(bob, InboxOpts{Mark: true, First: []string{"DONE:"}}); len(v.Entries) != 1 {
		t.Fatalf("first DONE: %+v", v.Entries)
	}
}

func TestWaitMarkCountsAsListeningAndRefusesAThread(t *testing.T) {
	e := newSurf(t)
	bob := e.agent("bob")
	if _, err := e.s.Inbox(t.Context(), bob, "", InboxOpts{Mark: true, Thread: "x"}); err == nil {
		t.Fatal("a thread watch with a mark was accepted")
	}
	a, _ := e.armOpts(bob, InboxOpts{Mark: true})
	a.still(t)
	deadline := time.Now().Add(5 * time.Second)
	for !e.s.board.Listening("bob") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !e.s.board.Listening("bob") {
		t.Fatal("a waiting wait is not listening")
	}
}
