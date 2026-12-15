package node

import (
	"context"
	"fmt"
	"github.com/wallter/a2p2/internal/store"
	"strings"
	"testing"
	"time"
)

// D118: the mark of a2p2 wait.

// lookCommit is a marked look followed by its commit, as the CLI does after printing.
func (e *surfEnv) lookCommit(agent string, o InboxOpts) InboxView {
	e.t.Helper()
	v := e.look(agent, o)
	if err := e.s.CommitMark(agent, v.Mark); err != nil {
		e.t.Fatal(err)
	}
	return v
}

func TestWaitMarkFiresOnceOnOldMailThenOnlyOnNewerAndMarksNothingSeen(t *testing.T) {
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	m1 := e.send(SendInput{Agent: alice, Text: "one", To: []string{bob}})
	m2 := e.send(SendInput{Agent: alice, Text: "two", To: []string{bob}})
	v := e.lookCommit(bob, InboxOpts{Mark: true})
	if v.Unread != 2 || v.Newest == nil || v.Newest.ID != m2.ID || v.Mark == "" {
		t.Fatalf("first wait: %d newest %+v", v.Unread, v.Newest)
	}
	if v := e.lookCommit(bob, InboxOpts{Mark: true}); v.Unread != 0 || v.Newest != nil {
		t.Fatalf("re-armed wait saw old mail: %d", v.Unread)
	}
	a, _ := e.armOpts(bob, InboxOpts{Mark: true})
	a.still(t)
	m3 := e.send(SendInput{Agent: alice, Text: "three", To: []string{bob}})
	r := <-a.ch
	if r.err != nil || r.v.Unread != 1 || r.v.Newest == nil || r.v.Newest.ID != m3.ID {
		t.Fatalf("newer mail: %d %v", r.v.Unread, r.err)
	}
	if got := e.inbox(bob); len(got) != 3 || got[0].ID != m1.ID {
		t.Fatalf("unread after waits: %d", len(got))
	}
}

func TestALookAdvancesNothingUntilItsCommitSoALostAnswerReportsTheMailAgain(t *testing.T) {
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	e.send(SendInput{Agent: alice, Text: "one", To: []string{bob}})
	for i := 0; i < 3; i++ { // answers lost: never committed
		if v := e.look(bob, InboxOpts{Mark: true}); v.Unread != 1 {
			t.Fatalf("look %d: %d", i, v.Unread)
		}
	}
	v := e.look(bob, InboxOpts{Mark: true})
	if err := e.s.CommitMark(bob, v.Mark); err != nil {
		t.Fatal(err)
	}
	if v := e.look(bob, InboxOpts{Mark: true}); v.Unread != 0 {
		t.Fatalf("after the commit: %d", v.Unread)
	}
	// Another agent cannot commit for bob, and an unknown token changes nothing.
	carol := e.agent("carol")
	e.send(SendInput{Agent: alice, Text: "two", To: []string{bob}})
	v = e.look(bob, InboxOpts{Mark: true})
	e.s.CommitMark(carol, v.Mark)
	e.s.CommitMark(bob, "nonsense")
	if v := e.look(bob, InboxOpts{Mark: true}); v.Unread != 1 {
		t.Fatalf("a foreign commit advanced it: %d", v.Unread)
	}
}

func TestWaitMarkCountsOnlyMailPassingFiltersAndKeepsAMarkPerFilter(t *testing.T) {
	e := newSurf(t)
	alice, bob, carol := e.agent("alice"), e.agent("bob"), e.agent("carol")
	e.send(SendInput{Agent: alice, Text: "DONE: a", To: []string{bob}})
	e.send(SendInput{Agent: carol, Text: "hello", To: []string{bob}})
	if v := e.lookCommit(bob, InboxOpts{Mark: true, From: []string{"alice"}}); v.Unread != 1 || !strings.HasPrefix(v.Newest.From, "alice") {
		t.Fatalf("from alice: %d", v.Unread)
	}
	if v := e.lookCommit(bob, InboxOpts{Mark: true, From: []string{"carol"}}); v.Unread != 1 {
		t.Fatalf("from carol: %d", v.Unread)
	}
	if v := e.lookCommit(bob, InboxOpts{Mark: true, First: []string{"BLOCKED"}}); v.Unread != 0 {
		t.Fatalf("first BLOCKED: %d", v.Unread)
	}
	if v := e.lookCommit(bob, InboxOpts{Mark: true, First: []string{"DONE:"}}); v.Unread != 1 {
		t.Fatalf("first DONE: %d", v.Unread)
	}
}

func TestWaitMarkOfEquivalentFiltersIsShared(t *testing.T) {
	e := newSurf(t)
	alice, bob, carol := e.agent("alice"), e.agent("bob"), e.agent("carol")
	e.send(SendInput{Agent: alice, Text: "a", To: []string{bob}})
	e.send(SendInput{Agent: carol, Text: "c", To: []string{bob}})
	if v := e.lookCommit(bob, InboxOpts{Mark: true, From: []string{"alice", "carol", "alice"}}); v.Unread != 2 {
		t.Fatalf("first: %d", v.Unread)
	}
	if v := e.lookCommit(bob, InboxOpts{Mark: true, From: []string{"carol", "alice"}}); v.Unread != 0 {
		t.Fatalf("reversed flags reported the same mail again: %d", v.Unread)
	}
}

func TestAFutureDatedMessageInOneRoomDoesNotHideALaterMessageInAnother(t *testing.T) {
	e := newSurf(t)
	var skew time.Duration
	e.now = func() time.Time { return time.Now().Add(skew) }
	e.restart()
	alice, bob := e.agent("alice"), e.agent("bob")
	if _, err := e.s.CreateRoom(context.Background(), "other"); err != nil {
		t.Fatal(err)
	}
	skew = 23 * time.Hour
	e.send(SendInput{Agent: alice, Room: "other", Text: "from a fast clock", To: []string{bob}})
	if v := e.lookCommit(bob, InboxOpts{Mark: true}); v.Unread != 1 {
		t.Fatalf("first: %d", v.Unread)
	}
	skew = 0
	later := e.send(SendInput{Agent: alice, Room: "local", Text: "a normal clock", To: []string{bob}})
	v := e.look(bob, InboxOpts{Mark: true})
	if v.Unread != 1 || v.Newest == nil || v.Newest.ID != later.ID {
		t.Fatalf("the later message was hidden: %d", v.Unread)
	}
}

func TestAMarkedWaitTakesNoBudgetAndWritesNoReceipt(t *testing.T) {
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	m1 := e.send(SendInput{Agent: alice, Text: "one", To: []string{bob}})
	for _, o := range []InboxOpts{{Mark: true, MaxBytes: MinInboxBytes}, {Mark: true, Ceiling: MinInboxBytes}, {Mark: true, Limit: 1}, {Mark: true, After: m1.ID}, {Mark: true, Thread: m1.ID}} {
		if _, err := e.s.Inbox(context.Background(), bob, "", o); err == nil {
			t.Fatalf("%+v was accepted", o)
		}
	}
	v := e.look(bob, InboxOpts{Mark: true})
	if v.Unread != 1 || v.Entries != nil || v.Newest == nil || v.Newest.ID != m1.ID {
		t.Fatalf("%+v", v)
	}
	res, err := e.s.Seen(context.Background(), bob, []store.Read{{Key: v.Newest.Key, Version: v.Newest.Version}})
	if err != nil || len(res) != 1 || res[0].Reason != SeenNotShown {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestMarkedWaitNamesTheNewestAndCountsAllWithNoEntries(t *testing.T) {
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	var last Sent
	for i := 0; i < 7; i++ {
		last = e.send(SendInput{Agent: alice, Text: "m", To: []string{bob}})
	}
	v := e.look(bob, InboxOpts{Mark: true})
	if v.Unread != 7 || v.Entries != nil || v.Newest == nil || v.Newest.ID != last.ID {
		t.Fatalf("%d unread, newest %+v", v.Unread, v.Newest)
	}
}

func TestABacklogPastTheBoundStaysQuietWithoutConfirmationAndNewMailWakesIt(t *testing.T) {
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	old := MaxReportedKeys
	MaxReportedKeys = 3
	t.Cleanup(func() { MaxReportedKeys = old })
	for i := 0; i < 4; i++ {
		e.send(SendInput{Agent: alice, Text: "m", To: []string{bob}})
	}
	if v := e.lookCommit(bob, InboxOpts{Mark: true}); v.Unread != 4 {
		t.Fatalf("first: %d", v.Unread)
	}
	for i := 0; i < 5; i++ { // re-armed again and again with nothing confirmed
		if v := e.lookCommit(bob, InboxOpts{Mark: true}); v.Unread != 0 {
			t.Fatalf("re-arm %d spun on the same backlog: %d", i, v.Unread)
		}
	}
	e.send(SendInput{Agent: alice, Text: "fresh", To: []string{bob}})
	if v := e.lookCommit(bob, InboxOpts{Mark: true}); v.Unread < 1 || v.Newest.Text != "fresh" {
		t.Fatalf("fresh mail did not wake it: %d", v.Unread)
	}
}

func TestAnIncompleteLookKeepsWhatWasReportedAndACompleteOneForgetsWhatIsNoLongerUnread(t *testing.T) {
	e := newSurf(t)
	a, b, c := Entry{Key: "a", Version: "1"}, Entry{Key: "b", Version: "1"}, Entry{Key: "c", Version: "1"}
	commit := func(counted, fresh []Entry, complete bool) {
		_, cur := e.s.freshOf("k", counted)
		tok := e.s.prepare("l", "k", cur, counted, fresh, complete)
		e.s.reported.mu.Lock()
		e.s.reported.m = map[string]*reportedSet{"k": e.s.reported.pending[tok].set}
		e.s.reported.mu.Unlock()
	}
	commit([]Entry{a, b}, []Entry{a, b}, true)
	// A stream is blocked: the look reached only c; b must stay suppressed.
	commit([]Entry{c}, []Entry{c}, false)
	if fresh, _ := e.s.freshOf("k", []Entry{a, b, c}); len(fresh) != 0 {
		t.Fatalf("the blocked stream's mail would be reported again: %+v", fresh)
	}
	commit([]Entry{c}, nil, true) // a and b were read
	if fresh, _ := e.s.freshOf("k", []Entry{a, b, c}); len(fresh) != 2 {
		t.Fatalf("a read message was kept: %+v", fresh)
	}
}

func TestTheStoredSetHoldsOnlyTheBoundedNewestSuffix(t *testing.T) {
	e := newSurf(t)
	old := MaxReportedKeys
	MaxReportedKeys = 3
	t.Cleanup(func() { MaxReportedKeys = old })
	var es []Entry
	for i := 0; i < 10; i++ {
		es = append(es, Entry{Key: strings.Repeat("k", i+1), Version: "v"})
	}
	tok := e.s.prepare("l", "k", nil, es, es, true)
	e.s.reported.mu.Lock()
	p := e.s.reported.pending[tok]
	e.s.reported.mu.Unlock()
	if len(p.set.order) != 3 || cap(p.set.order) != 3 || p.set.order[2] != reportedID(es[9]) || p.set.fp == "" {
		t.Fatalf("%d ids, cap %d, fp %q", len(p.set.order), cap(p.set.order), p.set.fp)
	}
}

func TestCommitsOutOfOrderNeitherLoseNorRepeatMail(t *testing.T) {
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	e.send(SendInput{Agent: alice, Text: "one", To: []string{bob}})
	a := e.look(bob, InboxOpts{Mark: true}) // A sees message 1 and pauses
	e.send(SendInput{Agent: alice, Text: "two", To: []string{bob}})
	e.lookCommit(bob, InboxOpts{Mark: true}) // B reports 1 and 2 and commits
	if err := e.s.CommitMark(bob, a.Mark); err != nil {
		t.Fatal(err)
	}
	if v := e.look(bob, InboxOpts{Mark: true}); v.Unread != 0 {
		t.Fatalf("the older commit undid the newer: %d reported again", v.Unread)
	}
}

// commitPrepared prepares a report of es for key as label "bob" and commits it.
func commitPrepared(e *surfEnv, agent, key string, es []Entry) {
	label, _ := e.s.label(agent)
	_, cur := e.s.freshOf(key, es)
	tok := e.s.prepare(label, key, cur, es, es, true)
	if err := e.s.CommitMark(agent, tok); err != nil {
		e.t.Fatal(err)
	}
}

func TestAStaleTokenDoesNotOverwriteAKeyEvictedAndRecreated(t *testing.T) {
	e := newSurf(t)
	bob := e.agent("bob")
	label, _ := e.s.label(bob)
	a, b := Entry{Key: "a", Version: "1"}, Entry{Key: "b", Version: "1"}
	stale := e.s.prepare(label, "k", nil, []Entry{a}, []Entry{a}, true) // made while k is absent
	for i := 0; i < MaxReportedMarks+1; i++ {
		commitPrepared(e, bob, "other"+strings.Repeat("x", i%7)+string(rune('A'+i%26))+time.Duration(i).String(), []Entry{a})
	}
	commitPrepared(e, bob, "k", []Entry{a, b}) // k recreated
	e.s.CommitMark(bob, stale)
	if fresh, _ := e.s.freshOf("k", []Entry{a, b}); len(fresh) != 0 {
		t.Fatalf("the stale commit overwrote the recreated mark: %d fresh", len(fresh))
	}
}

func TestACommitAfterManyOthersKeepsItsOwnMark(t *testing.T) {
	e := newSurf(t)
	bob := e.agent("bob")
	label, _ := e.s.label(bob)
	a := Entry{Key: "a", Version: "1"}
	tok := e.s.prepare(label, "k", nil, []Entry{a}, []Entry{a}, true)
	for i := 0; i < MaxReportedMarks+5; i++ {
		commitPrepared(e, bob, "o"+time.Duration(i).String(), []Entry{a})
	}
	e.s.CommitMark(bob, tok)
	if fresh, _ := e.s.freshOf("k", []Entry{a}); len(fresh) != 0 {
		t.Fatal("the commit evicted its own mark")
	}
}

func TestTheTotalOfRetainedIdsIsBoundedAndTheOldestSetsGoFirst(t *testing.T) {
	e := newSurf(t)
	bob := e.agent("bob")
	old := MaxReportedTotal
	MaxReportedTotal = 7
	t.Cleanup(func() { MaxReportedTotal = old })
	three := func(p string) []Entry {
		return []Entry{{Key: p + "1", Version: "v"}, {Key: p + "2", Version: "v"}, {Key: p + "3", Version: "v"}}
	}
	for _, k := range []string{"k1", "k2", "k3", "k4"} {
		commitPrepared(e, bob, k, three(k))
	}
	e.s.reported.mu.Lock()
	n := len(e.s.reported.m)
	_, has4 := e.s.reported.m["k4"]
	_, has1 := e.s.reported.m["k1"]
	e.s.reported.mu.Unlock()
	if n != 2 || !has4 || has1 {
		t.Fatalf("%d sets kept, newest kept %v, oldest kept %v", n, has4, has1)
	}
}

func TestAPreparedReportNeverEvictsTheMarkItWasPreparedAgainstAndTheCapHoldsAtOnce(t *testing.T) {
	e := newSurf(t)
	bob := e.agent("bob")
	label, _ := e.s.label(bob)
	old := MaxReportedTotal
	MaxReportedTotal = 9
	t.Cleanup(func() { MaxReportedTotal = old })
	three := func(p string) []Entry {
		return []Entry{{Key: p + "1", Version: "v"}, {Key: p + "2", Version: "v"}, {Key: p + "3", Version: "v"}}
	}
	for _, k := range []string{"k1", "k2", "k3"} {
		commitPrepared(e, bob, k, three(k))
	}
	// A new message for the oldest mark: its pending look would pass the cap.
	more := append(three("k1"), Entry{Key: "new", Version: "v"})
	_, cur := e.s.freshOf("k1", more)
	tok := e.s.prepare(label, "k1", cur, more, more[3:], true)
	e.s.reported.mu.Lock()
	total := 0
	for _, v := range e.s.reported.m {
		total += len(v.order)
	}
	for _, p := range e.s.reported.pending {
		total += len(p.set.order)
	}
	_, has1 := e.s.reported.m["k1"]
	e.s.reported.mu.Unlock()
	if total > MaxReportedTotal || !has1 {
		t.Fatalf("total %d (cap %d), the oldest mark kept: %v", total, MaxReportedTotal, has1)
	}
	e.s.CommitMark(bob, tok)
	if fresh, _ := e.s.freshOf("k1", more); len(fresh) != 0 {
		t.Fatalf("the re-armed wait reports again: %d", len(fresh))
	}
}

// BenchmarkWaitRearm measures filtering and mark lookup once the database
// has returned a backlog that the watcher already reported.
func BenchmarkWaitRearm(b *testing.B) {
	var s Surface
	es := make([]Entry, 1024)
	for i := range es {
		id := fmt.Sprintf("%064x", i)
		es[i] = Entry{Kind: EntryMessage, Key: id, Version: id}
	}
	token := s.prepare("bob", "wait", nil, es, es, true)
	s.reported.m = map[string]*reportedSet{"wait": s.reported.pending[token].set}
	f := inboxFilter{only: true}
	b.ReportAllocs()
	for b.Loop() {
		counted := f.narrow(es, nil)
		if fresh, _ := s.freshOf("wait", counted); len(counted) != len(es) || len(fresh) != 0 {
			b.Fatal("reported old mail")
		}
	}
}
