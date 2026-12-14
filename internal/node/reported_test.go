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
	if v.Unread != 2 || v.Newest == nil || v.Newest.ID != m2.ID {
		t.Fatalf("first wait: %d newest %+v", v.Unread, v.Newest)
	}
	// The same unread mail does not fire again.
	if v := e.look(bob, InboxOpts{Mark: true}); v.Unread != 0 || v.Newest != nil {
		t.Fatalf("re-armed wait saw old mail: : %d", v.Unread)
	}
	// A waiting call fires on newer mail only.
	a, _ := e.armOpts(bob, InboxOpts{Mark: true})
	a.still(t)
	m3 := e.send(SendInput{Agent: alice, Text: "three", To: []string{bob}})
	r := <-a.ch
	if r.err != nil || r.v.Unread != 1 || r.v.Newest == nil || r.v.Newest.ID != m3.ID {
		t.Fatalf("newer mail: %d %v", r.v.Unread, r.err)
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
	if v.Unread != 1 || !strings.HasPrefix(v.Newest.From, "alice") {
		t.Fatalf("from alice: : %d", v.Unread)
	}
	// Another filter has its own mark: carol's mail is still new to it.
	if v := e.look(bob, InboxOpts{Mark: true, From: []string{"carol"}}); v.Unread != 1 {
		t.Fatalf("from carol: : %d", v.Unread)
	}
	if v := e.look(bob, InboxOpts{Mark: true, First: []string{"BLOCKED"}}); v.Unread != 0 {
		t.Fatalf("first BLOCKED: : %d", v.Unread)
	}
	if v := e.look(bob, InboxOpts{Mark: true, First: []string{"DONE:"}}); v.Unread != 1 {
		t.Fatalf("first DONE: : %d", v.Unread)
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

func TestTwoMarkedWaitsForOneLabelAndFilterReportOneMessageExactlyOnce(t *testing.T) {
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	w1, _ := e.armOpts(bob, InboxOpts{Mark: true})
	w2, _ := e.armOpts(bob, InboxOpts{Mark: true})
	w1.still(t)
	w2.still(t)
	m := e.send(SendInput{Agent: alice, Text: "only one report", To: []string{bob}})
	var got []InboxView
	timeout := time.After(10 * time.Second)
	for len(got) == 0 {
		select {
		case r := <-w1.ch:
			got = append(got, r.v)
		case r := <-w2.ch:
			got = append(got, r.v)
		case <-timeout:
			t.Fatal("no wait reported the message")
		}
	}
	// The other stays waiting: it must not report the same message.
	select {
	case r := <-w1.ch:
		got = append(got, r.v)
	case r := <-w2.ch:
		got = append(got, r.v)
	case <-time.After(400 * time.Millisecond):
	}
	if len(got) != 1 || got[0].Unread != 1 || got[0].Newest == nil || got[0].Newest.ID != m.ID {
		t.Fatalf("%d waits reported: %+v", len(got), got)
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
	if v := e.look(bob, InboxOpts{Mark: true}); v.Unread != 1 {
		t.Fatalf("first: : %d", v.Unread)
	}
	skew = 0
	later := e.send(SendInput{Agent: alice, Room: "local", Text: "a normal clock", To: []string{bob}})
	v := e.look(bob, InboxOpts{Mark: true})
	if v.Unread != 1 || v.Newest == nil || v.Newest.ID != later.ID {
		t.Fatalf("the later message was hidden: : %d", v.Unread)
	}
}

func TestWaitMarkRefusesAfter(t *testing.T) {
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	m := e.send(SendInput{Agent: alice, Text: "one", To: []string{bob}})
	if _, err := e.s.Inbox(context.Background(), bob, "", InboxOpts{Mark: true, After: m.ID}); err == nil {
		t.Fatal("a marked wait with after was accepted")
	}
}

func TestAMarkedWaitTakesNoBudgetAndWritesNoReceipt(t *testing.T) {
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	m1 := e.send(SendInput{Agent: alice, Text: "one", To: []string{bob}})
	for _, o := range []InboxOpts{{Mark: true, MaxBytes: MinInboxBytes}, {Mark: true, Ceiling: MinInboxBytes}, {Mark: true, Limit: 1}} {
		if _, err := e.s.Inbox(context.Background(), bob, "", o); err == nil {
			t.Fatalf("%+v was accepted", o)
		}
	}
	v := e.look(bob, InboxOpts{Mark: true})
	if v.Unread != 1 || v.Entries != nil || v.Newest == nil || v.Newest.ID != m1.ID {
		t.Fatalf("a refused request consumed the mail: %+v", v)
	}
	// A marked wait keeps no receipt: Seen does not take what it only counted.
	res, err := e.s.Seen(context.Background(), bob, []store.Read{{Key: v.Newest.Key, Version: v.Newest.Version}})
	if err != nil || len(res) != 1 || res[0].Reason != SeenNotShown {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestWaitMarkOfEquivalentFiltersIsShared(t *testing.T) {
	e := newSurf(t)
	alice, bob, carol := e.agent("alice"), e.agent("bob"), e.agent("carol")
	e.send(SendInput{Agent: alice, Text: "a", To: []string{bob}})
	e.send(SendInput{Agent: carol, Text: "c", To: []string{bob}})
	if v := e.look(bob, InboxOpts{Mark: true, From: []string{"alice", "carol", "alice"}}); v.Unread != 2 {
		t.Fatalf("first: : %d", v.Unread)
	}
	if v := e.look(bob, InboxOpts{Mark: true, From: []string{"carol", "alice"}}); v.Unread != 0 {
		t.Fatalf("reversed flags reported the same mail again: : %d", v.Unread)
	}
}

func TestTheMarkCacheIsCappedAndDropsTheOldestAdvanced(t *testing.T) {
	e := newSurf(t)
	for i := 0; i < MaxReportedMarks+5; i++ {
		key := "k" + strings.Repeat("x", i)
		gen, _ := e.s.reportedSnapshot(key)
		e.s.advance(key, gen, nil, []Entry{{Key: "m"}}, true)
	}
	if got := len(e.s.reported.m); got != MaxReportedMarks {
		t.Fatalf("%d marks kept", got)
	}
	if _, ok := e.s.reported.m["k"]; ok {
		t.Fatal("the oldest mark was kept")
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

func TestAWaitPastItsBoundRepeatsAtMostOldReportsAndStillFiresOnFreshMail(t *testing.T) {
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	old := MaxReportedKeys
	MaxReportedKeys = 3
	t.Cleanup(func() { MaxReportedKeys = old })
	for i := 0; i < 5; i++ {
		e.send(SendInput{Agent: alice, Text: "m", To: []string{bob}})
	}
	v := e.look(bob, InboxOpts{Mark: true})
	if v.Unread != 5 {
		t.Fatalf("past the bound a wait still reports all of it: %d", v.Unread)
	}
	// Read and confirm everything; the next fresh message must still wake it.
	var reads []store.Read
	for _, x := range e.inbox(bob) {
		reads = append(reads, store.Read{Key: x.Key, Version: x.Version})
	}
	if _, err := e.s.Seen(context.Background(), bob, reads); err != nil {
		t.Fatal(err)
	}
	fresh := e.send(SendInput{Agent: alice, Text: "fresh", To: []string{bob}})
	v = e.look(bob, InboxOpts{Mark: true})
	if v.Unread != 1 || v.Newest == nil || v.Newest.ID != fresh.ID {
		t.Fatalf("fresh mail was missed: %d %+v", v.Unread, v.Newest)
	}
}

func TestAMarkEvictedAndRecreatedGivesAFreshGenerationSoTheStaleWaitLooksAgain(t *testing.T) {
	e := newSurf(t)
	msg := []Entry{{Key: "b", Version: "v"}}
	gen1, _ := e.s.reportedSnapshot("k")
	if !e.s.advance("k", gen1, nil, nil, true) { // gen of "k" now exists
		t.Fatal("advance refused")
	}
	genA, _ := e.s.reportedSnapshot("k")    // wait A looks
	for i := 0; i < MaxReportedMarks; i++ { // other keys evict "k"
		g, _ := e.s.reportedSnapshot("other" + strings.Repeat("x", i))
		e.s.advance("other"+strings.Repeat("x", i), g, nil, msg, true)
	}
	if g, _ := e.s.reportedSnapshot("k"); g != 0 {
		t.Fatalf("k was not evicted: %d", g)
	}
	genB, _ := e.s.reportedSnapshot("k") // wait B recreates it and reports the message
	if !e.s.advance("k", genB, msg, msg, true) {
		t.Fatal("wait B did not advance")
	}
	if e.s.advance("k", genA, msg, msg, true) {
		t.Fatal("wait A, with a generation from before the eviction, reported the same message")
	}
}

func TestAnIncompleteLookKeepsWhatWasReportedAndACompleteOneForgetsWhatIsNoLongerUnread(t *testing.T) {
	e := newSurf(t)
	a, b, c := Entry{Key: "a", Version: "1"}, Entry{Key: "b", Version: "1"}, Entry{Key: "c", Version: "1"}
	gen, _ := e.s.reportedSnapshot("k")
	if !e.s.advance("k", gen, []Entry{a, b}, []Entry{a, b}, true) {
		t.Fatal("advance refused")
	}
	// A stream is blocked on missing text: the look reached only c, so b is
	// not known to be read, and its unchanged version must stay suppressed.
	gen, _ = e.s.reportedSnapshot("k")
	if !e.s.advance("k", gen, []Entry{c}, []Entry{c}, false) {
		t.Fatal("advance refused")
	}
	_, rep := e.s.reportedSnapshot("k")
	if got := unreported([]Entry{a, b, c}, rep); len(got) != 0 {
		t.Fatalf("the blocked stream's mail would be reported again: %+v", got)
	}
	// A complete look that no longer counts a and b: they were read.
	gen, _ = e.s.reportedSnapshot("k")
	e.s.advance("k", gen, []Entry{c}, nil, true)
	_, rep = e.s.reportedSnapshot("k")
	if got := unreported([]Entry{a, b, c}, rep); len(got) != 2 {
		t.Fatalf("a read message was kept: %+v", got)
	}
}
