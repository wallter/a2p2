package node

import (
	"context"
	"crypto/sha512"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// D118: the mark of a2p2 wait.

func testWaitItem(key, version string) waitItem {
	return waitItem{entryPosition{record: key}, version}
}

// Mark tests supply items in final inbox order, without a room walk.
func (cur *reportedSet) freshOf(items []waitItem) waitReport {
	count := len(items)
	if cur != nil {
		for i := range items {
			if cur.lookup(reportedID(&items[i]), i) >= 0 {
				count--
			}
		}
	}
	return cur.report(items, count)
}

// lookCommit is a marked look followed by its commit, as the CLI does after printing.
func (e *surfEnv) lookCommit(agent string, o InboxOpts) InboxView {
	e.t.Helper()
	v := e.look(agent, o)
	if _, err := e.s.CommitMark(agent, v.Mark); err != nil {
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
	for range 2 { // The second call retries a lost commit reply.
		if ok, err := e.s.CommitMark(bob, v.Mark); err != nil || !ok {
			t.Fatalf("current mark confirmed=%v: %v", ok, err)
		}
	}
	if v := e.look(bob, InboxOpts{Mark: true}); v.Unread != 0 {
		t.Fatalf("after the commit: %d", v.Unread)
	}
	// Another agent cannot commit for bob, and an unknown token changes nothing.
	carol := e.agent("carol")
	if ok, err := e.s.CommitMark(carol, v.Mark); err != nil || ok {
		t.Fatalf("foreign retry confirmed=%v: %v", ok, err)
	}
	e.send(SendInput{Agent: alice, Text: "two", To: []string{bob}})
	v = e.look(bob, InboxOpts{Mark: true})
	if ok, err := e.s.CommitMark(carol, v.Mark); err != nil || ok {
		t.Fatalf("foreign mark confirmed=%v: %v", ok, err)
	}
	if ok, err := e.s.CommitMark(bob, "nonsense"); err != nil || ok {
		t.Fatalf("unknown mark confirmed=%v: %v", ok, err)
	}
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
	a, b, c := testWaitItem("a", "1"), testWaitItem("b", "1"), testWaitItem("c", "1")
	commit := func(counted []waitItem, complete bool) {
		report := e.s.reported.current("k").freshOf(counted)
		tok := e.s.prepare("l", "k", counted, report, complete)
		if ok, err := e.s.CommitMark("l@"+e.s.m.ID, tok); err != nil || !ok {
			t.Fatalf("commit: %v %v", ok, err)
		}
	}
	commit([]waitItem{a, b}, true)
	// A stream is blocked: the look reached only c; b must stay suppressed.
	commit([]waitItem{c}, false)
	if fresh := e.s.reported.current("k").freshOf([]waitItem{a, b, c}); fresh.count != 0 {
		t.Fatalf("the blocked stream's mail would be reported again: %+v", fresh)
	}
	commit([]waitItem{c}, true) // a and b were read
	if fresh := e.s.reported.current("k").freshOf([]waitItem{a, b, c}); fresh.count != 2 {
		t.Fatalf("a read message was kept: %+v", fresh)
	}
}

func TestTheStoredSetHoldsOnlyTheBoundedNewestSuffix(t *testing.T) {
	e := newSurf(t)
	old := MaxReportedKeys
	MaxReportedKeys = 3
	t.Cleanup(func() { MaxReportedKeys = old })
	var es []waitItem
	for i := 0; i < 10; i++ {
		es = append(es, testWaitItem(strings.Repeat("k", i+1), "v"))
	}
	tok := e.s.prepare("l", "k", es, e.s.reported.current("k").freshOf(es), true)
	e.s.reported.mu.Lock()
	p := e.s.reported.pending[tok]
	e.s.reported.mu.Unlock()
	if len(p.set.order) != 3 || cap(p.set.order) != 3 || p.set.order[2] != reportedID(&es[9]) || p.set.fp == "" {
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
	if ok, err := e.s.CommitMark(bob, a.Mark); err != nil || ok {
		t.Fatalf("superseded mark confirmed=%v: %v", ok, err)
	}
	if v := e.look(bob, InboxOpts{Mark: true}); v.Unread != 0 {
		t.Fatalf("the older commit undid the newer: %d reported again", v.Unread)
	}
}

// commitPrepared prepares a report of es for key as label "bob" and commits it.
func commitPrepared(e *surfEnv, agent, key string, es []waitItem) {
	label, _ := e.s.label(agent)
	report := e.s.reported.current(key).freshOf(es)
	tok := e.s.prepare(label, key, es, report, true)
	if _, err := e.s.CommitMark(agent, tok); err != nil {
		e.t.Fatal(err)
	}
}

func TestAStaleTokenDoesNotOverwriteAKeyEvictedAndRecreated(t *testing.T) {
	e := newSurf(t)
	bob := e.agent("bob")
	label, _ := e.s.label(bob)
	a, b := testWaitItem("a", "1"), testWaitItem("b", "1")
	stale := e.s.prepare(label, "k", []waitItem{a}, e.s.reported.current("k").freshOf([]waitItem{a}), true) // made while k is absent
	for i := 0; i < MaxReportedMarks+1; i++ {
		commitPrepared(e, bob, "other"+strings.Repeat("x", i%7)+string(rune('A'+i%26))+time.Duration(i).String(), []waitItem{a})
	}
	commitPrepared(e, bob, "k", []waitItem{a, b}) // k recreated
	e.s.CommitMark(bob, stale)
	if fresh := e.s.reported.current("k").freshOf([]waitItem{a, b}); fresh.count != 0 {
		t.Fatalf("the stale commit overwrote the recreated mark: %d fresh", fresh.count)
	}
}

func TestACommitAfterManyOthersKeepsItsOwnMark(t *testing.T) {
	e := newSurf(t)
	bob := e.agent("bob")
	label, _ := e.s.label(bob)
	a := testWaitItem("a", "1")
	tok := e.s.prepare(label, "k", []waitItem{a}, e.s.reported.current("k").freshOf([]waitItem{a}), true)
	for i := 0; i < MaxReportedMarks+5; i++ {
		commitPrepared(e, bob, "o"+time.Duration(i).String(), []waitItem{a})
	}
	e.s.CommitMark(bob, tok)
	if fresh := e.s.reported.current("k").freshOf([]waitItem{a}); fresh.count != 0 {
		t.Fatal("the commit evicted its own mark")
	}
}

func TestTheTotalOfRetainedIdsIsBoundedAndTheOldestSetsGoFirst(t *testing.T) {
	e := newSurf(t)
	bob := e.agent("bob")
	old := MaxReportedTotal
	MaxReportedTotal = 7
	t.Cleanup(func() { MaxReportedTotal = old })
	three := func(p string) []waitItem {
		return []waitItem{testWaitItem(p+"1", "v"), testWaitItem(p+"2", "v"), testWaitItem(p+"3", "v")}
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
	three := func(p string) []waitItem {
		return []waitItem{testWaitItem(p+"1", "v"), testWaitItem(p+"2", "v"), testWaitItem(p+"3", "v")}
	}
	for _, k := range []string{"k1", "k2", "k3"} {
		commitPrepared(e, bob, k, three(k))
	}
	// A new message for the oldest mark: its pending look would pass the cap.
	more := append(three("k1"), testWaitItem("new", "v"))
	report := e.s.reported.current("k1").freshOf(more)
	tok := e.s.prepare(label, "k1", more, report, true)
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
	if fresh := e.s.reported.current("k1").freshOf(more); fresh.count != 0 {
		t.Fatalf("the re-armed wait reports again: %d", fresh.count)
	}
}

func waitBacklog(size int) []waitItem {
	es := make([]waitItem, size)
	for i := range es {
		id := fmt.Sprintf("%064x", i)
		es[i] = testWaitItem(id, id)
	}
	return es
}

// Signal waits fingerprint every delivered batch, even below the mark cap.
func BenchmarkWaitFingerprint(b *testing.B) {
	for _, size := range []int{1, 16, 1024, 16384} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			es := waitBacklog(size)
			b.ReportAllocs()
			for b.Loop() {
				fingerprint(es)
			}
		})
	}
}

// BenchmarkWaitRearm measures mark lookup once the database
// has returned a backlog that the watcher already reported.
func BenchmarkWaitRearm(b *testing.B) {
	var s Surface
	es := waitBacklog(1024)
	token := s.prepare("bob", "wait", es, s.reported.current("wait").freshOf(es), true)
	s.reported.m = map[string]*reportedSet{"wait": s.reported.pending[token].set}
	b.ReportAllocs()
	for b.Loop() {
		if fresh := s.reported.current("wait").freshOf(es); fresh.count != 0 {
			b.Fatal("reported old mail")
		}
	}
}

// BenchmarkWaitChanged includes building a pending mark after a previously
// reported backlog changes. Editing the oldest message exercises the case
// where the newest message in the inbox is not the newest fresh message.
func BenchmarkWaitChanged(b *testing.B) {
	for _, size := range []int{1, 4, maxUnindexedVersions, maxUnindexedVersions + 1, 1024, 16384} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			var s Surface
			es := waitBacklog(size)
			token := s.prepare("bob", "wait", es, s.reported.current("wait").freshOf(es), true)
			s.reported.m = map[string]*reportedSet{"wait": s.reported.pending[token].set}
			delete(s.reported.pending, token)
			es[0].version = "edited"
			b.ReportAllocs()
			for b.Loop() {
				fresh := s.reported.current("wait").freshOf(es)
				if fresh.count != max(1, size-MaxReportedKeys) {
					b.Fatal("wrong count")
				}
				tok := s.prepare("bob", "wait", es, fresh, true)
				s.reported.ids -= len(s.reported.pending[tok].set.order)
				delete(s.reported.pending, tok)
			}
		})
	}
}

func TestWaitIndexRetainsEditsOnlyWhileScanIsIncomplete(t *testing.T) {
	items := waitBacklog(maxUnindexedVersions + 1)
	first := waitReport{count: len(items)}.nextSet(items, true)
	old := reportedID(&items[0])
	items[0].version = "edited"
	edit := reportedID(&items[0])
	if first.keys == nil || first.find(edit) >= 0 {
		t.Fatal("complete report missed an edit")
	}
	partial := first.freshOf(items[:1]).nextSet(items[:1], false)
	if partial.versions == nil || partial.find(old) < 0 || partial.find(edit) < 0 {
		t.Fatal("partial report lost a version")
	}
	items = append(items, testWaitItem("new", "original"))
	full := partial.freshOf(items).nextSet(items, true)
	if full.keys == nil || full.find(old) >= 0 || full.find(edit) < 0 {
		t.Fatal("complete report should retain only the current version")
	}
}

// Compare with a full list before truncating. Shuffle delivery order,
// change versions and alternate complete and interrupted scans.
func TestWaitReportMatchesFullList(t *testing.T) {
	// Exercise list-only marks, and transitions to and from indexed marks.
	for _, limit := range []int{7, 16} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			old := MaxReportedKeys
			MaxReportedKeys = limit
			t.Cleanup(func() { MaxReportedKeys = old })
			checkWaitReportAgainstList(t)
		})
	}
}

func checkWaitReportAgainstList(t *testing.T) {
	var s Surface
	s.reported.m = map[string]*reportedSet{}
	rng := rand.New(rand.NewPCG(1, 2))
	var prior []reportedKV
	for step := range 500 {
		var counted []waitItem
		var visible, fresh []reportedKV
		for _, i := range rng.Perm(20)[:1+rng.IntN(20)] {
			e := testWaitItem(fmt.Sprint(i), fmt.Sprint(rng.IntN(2)))
			e.position.seq = int64(len(counted) + 1)
			id := reportedID(&e)
			if !slices.Contains(prior, id) {
				fresh = append(fresh, id)
			}
			counted = append(counted, e)
			visible = append(visible, id)
		}
		w := newInboxWindow(inboxFilter{mark: true}, 1)
		w.prior = s.reported.current("wait")
		var preview []Entry
		for _, i := range rng.Perm(len(counted)) {
			e := counted[i]
			preview = w.add(preview, Entry{Kind: EntryMessage, Record: e.position.record, Key: e.position.record, Seq: e.position.seq, Version: e.version})
		}
		r := w.report()
		if r.count != len(fresh) {
			t.Fatalf("step %d: got %d, want %d", step, r.count, len(fresh))
		}
		if r.count == 0 {
			if len(preview) != 0 {
				t.Fatalf("step %d: preview for known mail", step)
			}
			continue
		}
		if len(preview) != 1 || (reportedKV{preview[0].Key, preview[0].Version}) != fresh[len(fresh)-1] || !slices.Equal(w.counted, counted) {
			t.Fatalf("step %d: wrong preview or inbox order", step)
		}
		complete := rng.IntN(2) == 0
		if complete {
			prior = slices.DeleteFunc(prior, func(id reportedKV) bool { return !slices.Contains(visible, id) })
		}
		prior = append(prior, fresh...)
		prior = prior[max(0, len(prior)-MaxReportedKeys):]
		next := r.nextSet(counted, complete)
		if !slices.Equal(next.order, prior) || cap(next.order) != len(prior) {
			t.Fatalf("step %d: got %v cap %d, want %v", step, next.order, cap(next.order), prior)
		}
		// Check the index directly. A replay in the same order can
		// bypass it, and a partial scan can retain several versions.
		for i, id := range prior {
			if pos := next.find(id); pos != i {
				t.Fatalf("step %d: %v at %d, want %d", step, id, pos, i)
			}
			if next.find(reportedKV{id.k, "unreported"}) >= 0 {
				t.Fatalf("step %d: accepted an unknown edit of %s", step, id.k)
			}
		}
		s.reported.m["wait"] = next
		if repeat := s.reported.current("wait").freshOf(counted); repeat.count != 0 {
			t.Fatalf("step %d: repeated %d messages, complete=%v visible=%v next=%v", step, repeat.count, complete, visible, next.order)
		}
	}
}

// A watcher can outlive the daemon. Its last batch must still match
// after an upgrade, including the separators and the order of edits.
func TestWaitFingerprintEncoding(t *testing.T) {
	entries := []waitItem{testWaitItem("one", "original"), testWaitItem("two", "edited")}
	for n, encoded := range []string{"", "one\x00original\x01", "one\x00original\x01two\x00edited\x01"} {
		sum := sha512.Sum384([]byte(encoded))
		if got, want := fingerprint(entries[:n]), fmt.Sprintf("%x", sum[:16]); got != want {
			t.Fatalf("batch of %d: got %s, want %s", n, got, want)
		}
	}
}

// An interrupted scan retains older marks from streams it could not
// reach. Adding c evicts a, even though the visible pair fits the limit.
func TestWaitDoesNotRepeatUnchangedPartialBacklog(t *testing.T) {
	old := MaxReportedKeys
	MaxReportedKeys = 2
	t.Cleanup(func() { MaxReportedKeys = old })
	var s Surface
	a, b, c := testWaitItem("a", ""), testWaitItem("b", ""), testWaitItem("c", "")
	scan := func(es []waitItem) waitReport {
		w := inboxWindow{prior: s.reported.current("wait")}
		for i := len(es) - 1; i >= 0; i-- {
			w.track(es[i])
		}
		return w.report()
	}
	commit := func(es []waitItem, complete bool) string {
		r := scan(es)
		batch := r.batch(es)
		s.reported.m = map[string]*reportedSet{"wait": r.nextSet(es, complete)}
		return batch
	}
	commit([]waitItem{a, b}, true)
	partial := commit([]waitItem{a, c}, false)
	replay := (&reportedSet{}).freshOf([]waitItem{a, c})
	if replay.batch([]waitItem{a, c}) != partial {
		t.Fatal("partial replay changed the batch")
	}
	restored := []waitItem{a, b, c}
	expanded := scan(restored)
	if expanded.count == 0 || expanded.batch(restored) == partial {
		t.Fatal("restored stream did not change the batch")
	}
	if r := scan([]waitItem{a, c}); r.count != 0 {
		t.Fatalf("unchanged partial scan reported %d messages again", r.count)
	}
	c.version = "edited"
	// The edit breaks the fingerprint match. Both the evicted a and the
	// new version of c are fresh against the retained index.
	edited := []waitItem{a, c}
	if r := scan(edited); r.count != 2 || r.nextSet(edited, true).order[1] != reportedID(&c) {
		t.Fatal("missed the edit")
	}
}

// A second CLI can finish its handoff while this one walks the room.
// Its commit must suppress the message before the second adapter runs.
func TestMarkedWaitObservesCommitDuringScan(t *testing.T) {
	e := newSurf(t)
	a, b := e.agent("alice"), e.agent("bob")
	e.send(SendInput{Agent: a, Text: "once"})
	opts := InboxOpts{Mark: true}
	first := e.look(b, opts)
	e.s.scanned = func(int, time.Time) {
		e.s.scanned = nil
		if _, err := e.s.CommitMark(b, first.Mark); err != nil {
			t.Fatal(err)
		}
	}
	if v := e.look(b, opts); v.Unread != 0 || v.Newest != nil || v.Mark != "" {
		t.Fatalf("already reported: %+v", v)
	}
}

// Compare the marked view with a full inbox across rooms. After an edit
// the newest fresh message can be older than all the other matches.
func TestMarkedWaitMatchesFullInboxAcrossRoomsAndEdits(t *testing.T) {
	e := newSurf(t)
	ctx := t.Context()
	a, editor, b := e.agent("alice"), e.agent("editor"), e.agent("bob")
	room, err := e.s.CreateRoom(ctx, "team")
	if err != nil {
		t.Fatal(err)
	}
	root := e.send(SendInput{Agent: a, Room: room.ID, Text: "original question"})
	reply := e.send(SendInput{Agent: a, Room: room.ID, ReplyTo: root.ID, To: []string{b}, Text: "READY: initial"})
	e.send(SendInput{Agent: a, Text: "READY: local"})
	e.send(SendInput{Agent: editor, Text: "READY: different author"})
	e.send(SendInput{Agent: a, Room: room.ID, Text: "unrelated"})
	opts := InboxOpts{Mark: true, From: []string{"alice"}, First: []string{"READY"}}
	f, err := e.s.filter(ctx, opts, "")
	if err != nil {
		t.Fatal(err)
	}
	for step := range 2 {
		if step == 1 {
			e.send(SendInput{Agent: editor, Room: room.ID, Replaces: reply.ID, Text: " READY: " + strings.Repeat("界", 100) + "\nsecond line"})
		}
		full, err := e.s.inbox(ctx, "bob", "", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		var want []Entry
		var batch []waitItem
		for _, x := range full.Entries {
			if !f.match(x) {
				continue
			}
			batch = append(batch, testWaitItem(x.Key, x.Version))
			if step == 0 || x.ID == reply.ID {
				want = append(want, x)
			}
		}
		if len(want) != 2-step {
			t.Fatal(want)
		}
		preview := []Entry{waitPreview(want[len(want)-1])}
		if err := e.s.markShortShared(ctx, preview); err != nil {
			t.Fatal(err)
		}
		signal := opts
		signal.SignalOnly = true
		if got := e.look(b, signal); got.Unread != len(want) || got.Newest != nil || got.Entries != nil || got.Mark == "" || got.Batch != fingerprint(batch) {
			t.Fatalf("step %d: signal %+v", step, got)
		}
		v := e.lookCommit(b, opts)
		if v.Unread != len(want) || v.More != 0 || v.Entries != nil || !reflect.DeepEqual(v.Newest, &preview[0]) {
			t.Fatalf("step %d: got %+v, want %+v", step, v.Newest, preview[0])
		}
		if step == 1 && (v.Newest.Text != "READY: "+strings.Repeat("界", NewestLineRunes-7) || v.Newest.ParentLine == "" || v.Newest.ChangedBy != editor) {
			t.Fatalf("edited preview: %+v", v.Newest)
		}
		if again := e.look(b, opts); again.Unread != 0 || again.Newest != nil {
			t.Fatal(again)
		}
	}
}

func TestSignalWaitWakesOnEditWithoutPreview(t *testing.T) {
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	m := e.send(SendInput{Agent: alice, Text: "READY first", To: []string{bob}})
	opts := InboxOpts{Mark: true, First: []string{"READY"}}
	if v := e.lookCommit(bob, opts); v.Unread != 1 {
		t.Fatal(v)
	}
	opts.SignalOnly = true
	a, _ := e.armOpts(bob, opts)
	a.still(t)
	e.send(SendInput{Agent: alice, Replaces: m.ID, Text: "READY revised"})
	select {
	case r := <-a.ch:
		if r.err != nil || r.v.Unread != 1 || r.v.Mark == "" || r.v.Newest != nil || r.v.Entries != nil {
			t.Fatalf("edited signal: %+v %v", r.v, r.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("edited message did not wake the signal wait")
	}
}

func TestSignalWaitMatchesOriginalSenderAndCurrentText(t *testing.T) {
	e := newSurf(t)
	a, b, editor := e.agent("alice"), e.agent("bob"), e.agent("editor")
	m := e.send(SendInput{Agent: a, Text: "draft", To: []string{b}})
	e.send(SendInput{Agent: editor, Replaces: m.ID, Text: "\u3000READY: revised"})
	e.send(SendInput{Agent: editor, Text: "READY: separate", To: []string{b}})
	opts := InboxOpts{Mark: true, SignalOnly: true, From: []string{a}, First: []string{"READY"}}
	if v := e.lookCommit(b, opts); v.Unread != 1 || v.Mark == "" || v.Newest != nil {
		t.Fatal(v)
	}
	opts.SignalOnly = false
	if v := e.look(b, opts); v.Unread != 0 || v.Mark != "" {
		t.Fatalf("preview repeated a committed signal: %+v", v)
	}
	e.send(SendInput{Agent: editor, Replaces: m.ID, Text: "READY: revised again"})
	if v := e.look(b, opts); v.Unread != 1 || v.Newest == nil || v.Newest.ID != m.ID {
		t.Fatalf("missed new version: %+v", v)
	}
}

func TestSignalBatchTracksAllMatchingVersions(t *testing.T) {
	e := newSurf(t)
	a, b := e.agent("alice"), e.agent("bob")
	send := func(text string) { e.send(SendInput{Agent: a, Text: text, To: []string{b}}) }
	first := e.send(SendInput{Agent: a, Text: "READY: first", To: []string{b}})
	opts := InboxOpts{Mark: true, SignalOnly: true, First: []string{"READY"}}
	one := e.lookCommit(b, opts)
	send("READY: first")
	two := e.lookCommit(b, opts)
	if one.Overlap || !two.Overlap || one.Batch == "" || two.Batch == "" || one.Batch == two.Batch || two.Unread != 1 {
		t.Fatal("distinct messages with identical text must change the batch")
	}
	e.s.reported = reportedMarks{}
	send("unrelated")
	replay := e.lookCommit(b, opts)
	if replay.Overlap || replay.Unread != 2 || replay.Batch != two.Batch || replay.Mark == two.Mark {
		t.Fatal("a new mark for the same matches must keep the batch")
	}
	e.send(SendInput{Agent: a, Replaces: first.ID, Text: "READY: edited"})
	edited := e.lookCommit(b, opts)
	if !edited.Overlap || edited.Unread != 1 || edited.Batch == "" || edited.Batch == two.Batch {
		t.Fatal("edit did not change the batch")
	}
	if quiet := e.look(b, opts); quiet.Overlap || quiet.Unread != 0 || quiet.Batch != "" {
		t.Fatal("quiet wait returned a batch")
	}
	e.read(b)
	send("READY: after review")
	if next := e.lookCommit(b, opts); next.Overlap || next.Unread != 1 {
		t.Fatalf("after draining: %+v", next)
	}
}

// Confirm the first page after the watcher has read both messages, but
// before it starts sleeping. The second message must beat the short wait.
func TestGroupRechecksWhenPriorPageIsConfirmed(t *testing.T) {
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	e.send(SendInput{Agent: alice, To: []string{bob}, Text: "first"})
	o := InboxOpts{Mark: true, SignalOnly: true}
	if v := e.lookCommit(bob, o); v.Unread != 1 {
		t.Fatal(v.Unread)
	}
	page := e.inbox(bob)
	second := e.send(SendInput{Agent: alice, To: []string{bob}, Text: "second"})
	e.s.scanned = func(int, time.Time) {
		e.s.scanned = nil
		e.confirmPage(bob, page)
	}
	o.Wait = time.Second
	o.Group = 8 * time.Second
	v := e.lookCommit(bob, o)
	if v.Unread != 1 || v.Overlap || v.Mark == "" {
		t.Fatalf("follow-up delayed or stale: %+v", v)
	}
	onlyEntry(t, e.inbox(bob), second.ID)
	if next := e.look(bob, InboxOpts{Mark: true, SignalOnly: true}); next.Unread != 0 {
		t.Fatal("duplicate report")
	}
}

func TestGroupKeepsPauseWhenSeenNextReturnsMoreMail(t *testing.T) {
	e := newSurf(t)
	a, b := e.agent("alice"), e.agent("bob")
	e.send(SendInput{Agent: a, To: []string{b}, Text: "first"})
	o := InboxOpts{Mark: true, SignalOnly: true}
	e.lookCommit(b, o)
	first := e.inbox(b)[0]
	second := e.send(SendInput{Agent: a, To: []string{b}, Text: "second"})
	e.s.scanned = func(int, time.Time) {
		e.s.scanned = nil
		res, page, err := e.s.SeenNext(t.Context(), b, []store.Read{{Key: first.Key, Version: first.Version}}, "", InboxOpts{})
		if err != nil || len(res) != 1 || !res[0].Confirmed {
			t.Fatalf("seen next: %v %v", res, err)
		}
		onlyEntry(t, page.Entries, second.ID)
	}
	o.Wait = 250 * time.Millisecond
	o.Group = 8 * time.Second
	if v := e.look(b, o); v.Mark != "" || v.Unread != 0 {
		t.Fatalf("duplicate prompt during combined read: %+v", v)
	}
	if len(e.s.reported.groups) != 0 {
		t.Fatal("group listener survived timeout")
	}
	if v := e.look(b, InboxOpts{Mark: true, SignalOnly: true}); v.Unread != 1 {
		t.Fatal("follow-up hidden without confirmation")
	}
}

func TestGroupedConfirmationsMatchAgentFilterAndVersion(t *testing.T) {
	for _, size := range []int{1, maxUnindexedVersions + 1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			items := waitBacklog(size)
			items[size-1] = testWaitItem("first", "v1")
			checkGroupedConfirmations(t, waitReport{count: size}.nextSet(items, true))
		})
	}
}

func checkGroupedConfirmations(t *testing.T, prior *reportedSet) {
	r := reportedMarks{m: map[string]*reportedSet{
		"one": prior,
		"two": {order: []reportedKV{{"second", "v2"}}},
	}}
	first, stop := r.watchConfirmations("bob", "one")
	another, stopAnother := r.watchConfirmations("bob", "one")
	other, stopOther := r.watchConfirmations("bob", "two")
	results := []SeenResult{{Key: "first", Version: "v1", Confirmed: true}}
	r.confirmed("alice", results)
	r.confirmed("bob", []SeenResult{{Key: "first", Version: "v1"}, {Key: "first", Version: "v0", Confirmed: true}})
	if len(first)+len(another)+len(other) != 0 {
		t.Fatal("foreign, rejected or stale confirmation interrupted grouping")
	}
	for range 2 {
		r.confirmed("bob", results)
	}
	if len(first) != 1 || len(another) != 1 || len(other) != 0 {
		t.Fatal("expected one recheck per matching wait")
	}
	stop()
	stopAnother()
	stopOther()
	if len(r.groups) != 0 {
		t.Fatal("leaked registrations")
	}
}

// Confirm pages from another call. A partial confirmation still leaves
// overlap. The empty filtered follow-up lets the watcher look again.
func TestGroupedWaitRechecksUntilOverlapClears(t *testing.T) {
	e := newSurf(t)
	a, b := e.agent("alice"), e.agent("bob")
	for _, text := range []string{"first", "second"} {
		e.send(SendInput{Agent: a, To: []string{b}, Text: text})
	}
	o := InboxOpts{Mark: true, SignalOnly: true}
	e.lookCommit(b, o)
	page := e.inbox(b)
	if len(page) != 2 {
		t.Fatalf("got %d entries", len(page))
	}
	e.send(SendInput{Agent: a, To: []string{b}, Text: "third"})
	scans := make(chan struct{}, 8)
	e.s.scanned = func(int, time.Time) {
		select {
		case scans <- struct{}{}:
		default:
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	o.Wait, o.Group = 10*time.Second, 8*time.Second
	done := make(chan inboxResult, 1)
	go func() {
		v, err := e.s.Inbox(ctx, b, "", o)
		done <- inboxResult{v, err, time.Now()}
	}()
	scan := func() {
		t.Helper()
		select {
		case <-scans:
		case r := <-done:
			t.Fatalf("ended while grouped: %+v", r)
		case <-time.After(3 * time.Second):
			t.Fatal("no recheck")
		}
	}
	scan()
	e.confirmPage(b, page[:1])
	scan()
	last := page[1]
	_, next, err := e.s.SeenNext(ctx, b, []store.Read{{Key: last.Key, Version: last.Version}}, "", InboxOpts{First: []string{"missing"}})
	if err != nil || len(next.Entries) != 0 {
		t.Fatalf("follow-up: %v %v", next.Entries, err)
	}
	select {
	case r := <-done:
		if r.err != nil || r.v.Unread != 1 || r.v.Mark == "" || r.v.Overlap {
			t.Fatalf("after confirmation: %+v", r)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("wait kept sleeping after both confirmations")
	}
}

func TestCanceledGroupingRemovesConfirmationListener(t *testing.T) {
	e := newSurf(t)
	a, b := e.agent("alice"), e.agent("bob")
	e.send(SendInput{Agent: a, To: []string{b}, Text: "first"})
	o := InboxOpts{Mark: true, SignalOnly: true}
	e.lookCommit(b, o)
	e.send(SendInput{Agent: a, To: []string{b}, Text: "second"})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	e.s.scanned = func(int, time.Time) { cancel() }
	o.Group, o.Wait = 8*time.Second, 10*time.Second
	v, err := e.s.Inbox(ctx, b, "", o)
	if err != context.Canceled || v.Mark != "" || len(e.s.reported.groups) != 0 || e.s.Listening("bob") {
		t.Fatalf("canceled group: %+v %v", v, err)
	}
}

// Ack can clear the last overlapping message before the watcher begins
// its pause. The CLI and MCP need not supply the current version.
func TestGroupedWaitRechecksAfterHandlingEdit(t *testing.T) {
	e := newSurf(t)
	a, b := e.agent("alice"), e.agent("bob")
	first := e.send(SendInput{Agent: a, To: []string{b}, Text: "draft"})
	e.send(SendInput{Agent: a, Replaces: first.ID, Text: "ready now"})
	o := InboxOpts{Mark: true, SignalOnly: true, First: []string{"ready"}}
	e.lookCommit(b, o)
	page := e.inbox(b)
	if len(page) != 1 || page[0].Version == first.ID {
		t.Fatalf("expected edit: %+v", page)
	}
	next := e.send(SendInput{Agent: a, To: []string{b}, Text: "ready later"})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	scans := 0
	e.s.scanned = func(int, time.Time) {
		scans++
		if scans == 1 {
			if _, err := e.s.Ack(ctx, b, first.ID, ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	o.Group, o.Wait = 8*time.Second, 10*time.Second
	v, err := e.s.Inbox(ctx, b, "", o)
	if err != nil || v.Unread != 1 || v.Overlap || v.Mark == "" || scans != 2 {
		t.Fatalf("after handling: scans=%d view=%+v err=%v", scans, v, err)
	}
	if entries := e.inbox(b); len(entries) != 1 || entries[0].ID != next.ID {
		t.Fatalf("remaining mail: %+v", entries)
	}
}

func TestOnlyNewHandlingOfReportedVersionInterruptsGrouping(t *testing.T) {
	e := newSurf(t)
	a, b := e.agent("alice"), e.agent("bob")
	m := e.send(SendInput{Agent: a, To: []string{b}, Text: "ready"})
	o := InboxOpts{Mark: true, SignalOnly: true}
	e.lookCommit(b, o)
	filter, err := e.s.filter(t.Context(), o, "")
	if err != nil {
		t.Fatal(err)
	}
	key := reportedKey("bob", "", filter)
	ch, stop := e.s.reported.watchConfirmations("bob", key)
	defer stop()
	e.inbox(b)
	e.send(SendInput{Agent: a, Replaces: m.ID, Text: "updated"})
	if _, err := e.s.Ack(t.Context(), b, m.ID, m.ID); err == nil || len(ch) != 0 {
		t.Fatalf("stale ack: %v, signals %d", err, len(ch))
	}
	page := e.inbox(b)
	if len(page) != 1 || page[0].Version == m.ID {
		t.Fatalf("expected updated message: %+v", page)
	}
	e.lookCommit(b, o)
	if h, err := e.s.Ack(t.Context(), b, m.ID, page[0].Version); err != nil || h.Already || len(ch) != 1 {
		t.Fatalf("first ack: %+v %v, signals %d", h, err, len(ch))
	}
	<-ch
	if h, err := e.s.Ack(t.Context(), b, m.ID, ""); err != nil || !h.Already || len(ch) != 0 {
		t.Fatalf("duplicate ack: %+v %v, signals %d", h, err, len(ch))
	}
}

// A quiet watcher needs only the inbox wake. Restore the confirmation
// listener before scanning the arrival, even if the reader is faster
// than the watcher can enter its grouping pause.
func TestGroupedWaitDropsIdleListenerAndRearmsBeforeScan(t *testing.T) {
	e := newSurf(t)
	a, b := e.agent("alice"), e.agent("bob")
	e.send(SendInput{Agent: a, To: []string{b}, Text: "first"})
	o := InboxOpts{Mark: true, SignalOnly: true}
	e.lookCommit(b, o)
	page := e.inbox(b)

	e.s.waiting = func() {
		e.s.waiting = nil
		if len(e.s.reported.groups) != 0 {
			t.Error("idle wait still subscribed to confirmations")
		}
		e.send(SendInput{Agent: a, To: []string{b}, Text: "second"})
		e.s.scanned = func(int, time.Time) {
			e.s.scanned = nil
			e.confirmPage(b, page)
		}
	}
	o.Wait, o.Group = 2*time.Second, 8*time.Second
	v := e.lookCommit(b, o)
	if v.Unread != 1 || v.Overlap || v.Mark == "" || len(e.s.reported.groups) != 0 {
		t.Fatalf("after idle wait: %+v", v)
	}
}

func TestGroupedPollLeavesOverlapForNextWait(t *testing.T) {
	e := newSurf(t)
	a, b := e.agent("alice"), e.agent("bob")
	e.send(SendInput{Agent: a, To: []string{b}, Text: "first"})
	o := InboxOpts{Mark: true, SignalOnly: true}
	e.lookCommit(b, o)
	e.send(SendInput{Agent: a, To: []string{b}, Text: "second"})
	o.Group = time.Second
	if v := e.look(b, o); v.Mark != "" || v.Unread != 0 {
		t.Fatalf("zero wait bypassed grouping: %+v", v)
	}
	o.Group = 0
	if v := e.lookCommit(b, o); v.Unread != 1 || !v.Overlap {
		t.Fatalf("expected one fresh arrival after grouping: %+v", v)
	}
}

func TestWaitSharesReportsWhenSenderLabelAlreadyCoversMachine(t *testing.T) {
	e := newSurf(t)
	alice, bob, carol := e.agent("alice"), e.agent("bob"), e.agent("carol")
	e.send(SendInput{Agent: alice, Text: "ready: one", To: []string{bob}})
	e.send(SendInput{Agent: carol, Text: "ready: two", To: []string{bob}})
	check := func(want int, signal bool, from ...string) {
		t.Helper()
		v := e.lookCommit(bob, InboxOpts{Mark: true, SignalOnly: signal, From: from, First: []string{"ready"}})
		if v.Unread != want {
			t.Errorf("from %v: got %d new, want %d", from, v.Unread, want)
		}
	}
	check(2, true, alice, "alice", carol)
	check(0, false, carol, "alice")
	check(0, true, "alice", carol, alice)
	// A machine-specific wait remains distinct even if the label
	// currently has just one sender. Other machines may join later.
	check(2, true, alice, carol)
	e.send(SendInput{Agent: alice, Text: "ready: three", To: []string{bob}})
	check(1, false, "alice", carol)
	check(0, true, "alice", alice, carol)
	if _, err := e.s.Inbox(t.Context(), bob, "", InboxOpts{Mark: true, From: []string{"alice", "alice@bad-machine"}}); err == nil || !strings.Contains(err.Error(), "names no machine") {
		t.Fatalf("expected unknown machine error, got %v", err)
	}
}
