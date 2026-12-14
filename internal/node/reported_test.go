package node

import (
	"context"
	"github.com/wallter/a2p2/internal/store"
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

func TestWaitMarkTakesTheCheckAndTheAdvanceAsOneStepAndNeverGoesBackwards(t *testing.T) {
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	m1 := e.send(SendInput{Agent: alice, Text: "one", To: []string{bob}})
	m2 := e.send(SendInput{Agent: alice, Text: "two", To: []string{bob}})
	f := inboxFilter{only: true}
	key := reportedKey("bob", "", f)
	_, seen1 := e.s.withReported(f, key) // two waits read the same (empty) mark
	_, seen2 := e.s.withReported(f, key)
	a1, a2 := Entry{ID: m1.ID}, Entry{ID: m2.ID}
	a1.Created, a2.Created = time.Unix(1, 0), time.Unix(2, 0)
	if !e.s.advance(key, seen1, &a2) {
		t.Fatal("the first wait did not advance")
	}
	if e.s.advance(key, seen2, &a1) {
		t.Fatal("a wait with a stale mark advanced it: it must look again")
	}
	_, now := e.s.withReported(f, key)
	if now == nil || now.ID != m2.ID {
		t.Fatalf("mark %+v", now)
	}
	if !e.s.advance(key, now, &a1) { // an older candidate is accepted but changes nothing
		t.Fatal("advance refused")
	}
	if _, now = e.s.withReported(f, key); now.ID != m2.ID {
		t.Fatalf("the mark went backwards: %+v", now)
	}
}

func TestARefusedMarkedWaitAdvancesNothingAndWritesNoReceipt(t *testing.T) {
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	m1 := e.send(SendInput{Agent: alice, Text: "one", To: []string{bob}})
	_, err := e.s.Inbox(context.Background(), bob, "", InboxOpts{Mark: true, MaxBytes: MinInboxBytes, Ceiling: MinInboxBytes,
		Size: func(InboxView) int { return MaxInboxBytes }})
	if err == nil {
		t.Fatal("the read was not refused")
	}
	v := e.look(bob, InboxOpts{Mark: true})
	if len(v.Entries) != 1 || v.Newest == nil || v.Newest.ID != m1.ID {
		t.Fatalf("the refused read consumed the mail: %+v", v.Entries)
	}
	// A marked wait keeps no receipt: Seen does not take what it only counted.
	res, err := e.s.Seen(context.Background(), bob, []store.Read{{Key: v.Entries[0].Key, Version: v.Entries[0].Version}})
	if err != nil || len(res) != 1 || res[0].Reason != SeenNotShown {
		t.Fatalf("seen after a marked wait: %+v %v", res, err)
	}
}

func TestWaitMarkOfEquivalentFiltersIsShared(t *testing.T) {
	e := newSurf(t)
	alice, bob, carol := e.agent("alice"), e.agent("bob"), e.agent("carol")
	e.send(SendInput{Agent: alice, Text: "a", To: []string{bob}})
	e.send(SendInput{Agent: carol, Text: "c", To: []string{bob}})
	if v := e.look(bob, InboxOpts{Mark: true, From: []string{"alice", "carol", "alice"}}); len(v.Entries) != 2 {
		t.Fatalf("first: %+v", v.Entries)
	}
	if v := e.look(bob, InboxOpts{Mark: true, From: []string{"carol", "alice"}}); len(v.Entries) != 0 {
		t.Fatalf("reversed flags reported the same mail again: %+v", v.Entries)
	}
}

func TestTheMarkCacheIsCappedAndDropsTheOldestAdvanced(t *testing.T) {
	e := newSurf(t)
	for i := 0; i < MaxReportedMarks+5; i++ {
		n := Entry{ID: "m", Created: time.Unix(int64(i+1), 0)}
		e.s.advance("k"+strings.Repeat("x", i), nil, &n)
	}
	if got := len(e.s.reported.m); got != MaxReportedMarks {
		t.Fatalf("%d marks kept", got)
	}
	if _, ok := e.s.reported.m["k"]; ok {
		t.Fatal("the oldest mark was kept")
	}
}

func TestMarkedWaitNamesTheNewestAcrossPagesAndCountsAll(t *testing.T) {
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	var last Sent
	for i := 0; i < 7; i++ {
		last = e.send(SendInput{Agent: alice, Text: "m", To: []string{bob}})
	}
	v := e.look(bob, InboxOpts{Mark: true, Limit: 3})
	if len(v.Entries) != 3 || v.More != 4 || v.Newest == nil || v.Newest.ID != last.ID {
		t.Fatalf("%d entries, more %d, newest %+v", len(v.Entries), v.More, v.Newest)
	}
}
