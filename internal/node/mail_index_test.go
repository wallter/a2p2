package node

import (
	"context"
	"fmt"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// inboxWithoutIndex is the inbox of a walk that decides every record again.
func inboxWithoutIndex(ctx context.Context, m *Machine, room, agent string) (out InboxView, err error) {
	err = m.view(ctx, room, func(v *roomView) error {
		v.mail = new(mailIndex)
		g, err := v.agent(agent)
		if err == nil {
			out.Entries, out.Waiting, err = v.listing(g, agent, nil)
		}
		return err
	})
	return out, err
}

// lookAgain reads an inbox as the index has it and as a walk that decides every
// record again has it. They must agree, in what they show and what they wait for.
func lookAgain(t testing.TB, m *Machine, room, agent string) []Entry {
	t.Helper()
	warm, err := m.Inbox(t.Context(), room, agent)
	if err != nil {
		t.Fatal(err)
	}
	cold, err := inboxWithoutIndex(t.Context(), m, room, agent)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(warm.Entries, cold.Entries) || !reflect.DeepEqual(warm.Waiting, cold.Waiting) {
		t.Fatalf("with the index %q, waiting %+v\nwithout it %q, waiting %+v", kinds(warm.Entries), warm.Waiting, kinds(cold.Entries), cold.Waiting)
	}
	return warm.Entries
}

func (r *rig) again(agent string, want ...string) {
	r.t.Helper()
	wantKinds(r.t.(*testing.T), lookAgain(r.t, r.m, mRoom, agent), want...)
}

func TestARereadDecodesOnlyWhatCanStillMatter(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	var decoded atomic.Int64
	r.m.keepHook = func() { decoded.Add(1) }
	reads := func() int64 {
		t.Helper()
		decoded.Store(0)
		if _, err := r.m.Inbox(t.Context(), mRoom, "bob"); err != nil {
			t.Fatal(err)
		}
		return decoded.Load()
	}
	r.level("bob", store.LevelAddressed)
	for range walkBatch {
		r.send("alice", Draft{To: r.to("carol"), Text: "for carol"})
		r.send("alice", Draft{Text: "a post the level keeps out"})
	}
	if n := reads(); n < 2*walkBatch {
		t.Fatalf("the first walk decoded %d records", n)
	}
	if n := reads(); n != 0 {
		t.Fatalf("a silent room cost %d records", n)
	}
	r.send("alice", Draft{To: r.to("bob"), Text: "for bob"})
	r.send("alice", Draft{To: r.to("carol"), Text: "for carol"})
	r.again("bob", "message:for bob")
	if n := reads(); n > 2 { // the message, and the first of the stream
		t.Fatalf("one unread message among %d records cost %d", 2*walkBatch+2, n)
	}
}

func TestTheIndexHidesNoMailThatArrivesAfterASilentWalk(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.level("bob", store.LevelAddressed)
	r.send("alice", Draft{To: r.to("carol")})
	r.again("bob")
	r.send("alice", Draft{To: r.to("bob"), Text: "for bob"})
	r.again("bob", "message:for bob")
	r.restart() // the index is empty, and a new epoch links to the last
	r.again("bob", "message:for bob")
	r.send("alice", Draft{Text: "@everyone new epoch"})
	r.again("bob", "message:for bob", "message:@everyone new epoch")
	r.read("bob")
	r.again("bob")
}

func TestATextThatArrivesLateInTheMiddleOfAStreamIsShown(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.level("bob", store.LevelAddressed)
	key, prev := remoteKey("lead"), ""
	put := func(seq int64, text string, to []core.Addressee, whole bool) (repair func()) {
		rec, err := core.NewRecord(key, core.RecordFields{Room: mRoom, Epoch: "00000000000000f1", Seq: seq, Prev: prev,
			Kind: core.KindMessage, Agent: "lead", Created: r.now, Text: text, To: to})
		if err != nil {
			t.Fatal(err)
		}
		prev = rec.ID()
		store1 := func(rec *core.Record, want store.Outcome) {
			t.Helper()
			v, err := rec.Verified(testKeys)
			if err != nil {
				t.Fatal(err)
			}
			if out, err := r.st.PutRecord(t.Context(), v, store.PutOpts{Now: r.now, MayRead: true}); err != nil || out != want {
				t.Fatalf("put: %s %v", out, err)
			}
		}
		if whole {
			store1(rec, store.OutcomeStored)
			return nil
		}
		store1(rec.WithoutBody(), store.OutcomeStored)
		return func() { t.Helper(); store1(rec, store.OutcomeRepaired) }
	}
	put(1, "a post", nil, true)
	repair := put(2, "@everyone late", nil, false)
	put(3, "for bob", r.to("bob"), true)
	r.again("bob")
	r.again("bob")
	repair()
	r.again("bob", "message:@everyone late", "message:for bob")
}

// A stream starts for the reader once it has passed what its first record links
// to, also if the index knows that the first record is nothing for it.
func TestASkippedFirstRecordStillWaitsForItsLinks(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.level("bob", store.LevelAddressed)
	key := remoteKey("lead")
	f := core.RecordFields{Room: mRoom, Epoch: "00000000000000f1", Seq: 1, Kind: core.KindMessage, Agent: "lead", Created: r.now,
		Text: "for bob, late", To: r.to("bob")}
	first, err := core.NewRecord(key, f)
	if err != nil {
		t.Fatal(err)
	}
	put := func(rec *core.Record) {
		t.Helper()
		v, err := rec.Verified(testKeys)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.st.PutRecord(t.Context(), v, store.PutOpts{Now: r.now, MayRead: true}); err != nil {
			t.Fatal(err)
		}
	}
	put(first.WithoutBody())
	next := core.RecordFields{Epoch: "00000000000000f2", Seq: 1, Kind: core.KindMessage, Agent: "lead",
		Links: []core.Link{{Epoch: f.Epoch, Seq: 1, ID: first.ID()}}, Text: "for carol", To: r.to("carol")}
	second := r.put(key, next)
	next.Seq, next.Prev, next.Links, next.Text, next.To = 2, second.ID(), nil, "for bob", r.to("bob")
	r.put(key, next)
	if _, err := r.m.Skipped(t.Context(), mRoom, "bob"); err != nil { // knows the record for carol
		t.Fatal(err)
	}
	r.again("bob")
	put(first)
	r.again("bob", "message:for bob, late", "message:for bob")
}

func TestALevelChangeIsDecidedAgain(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.level("bob", store.LevelNone)
	r.send("alice", Draft{To: r.to("bob"), Text: "muted"})
	r.again("bob")
	r.level("bob", store.LevelAll)
	r.again("bob")
	r.send("alice", Draft{Text: "a post"})
	r.again("bob", "message:a post")
	r.level("bob", store.LevelAddressed)
	r.again("bob")
	es, err := r.m.Skipped(t.Context(), mRoom, "bob")
	if err != nil {
		t.Fatal(err)
	}
	wantKinds(t, es, "message:muted", "message:a post")
}

// Two sessions of one agent: the receipt of the first is written after the
// second has walked past the withdrawal, which nobody had been shown then.
func TestAReceiptWrittenAfterAWalkBringsTheNoticeOfAWithdrawalAndAnEdit(t *testing.T) {
	t.Parallel()
	for _, change := range []string{EntryWithdrawn, EntryReplaced} {
		r := newRig(t)
		r.level("bob", store.LevelAll)
		id := r.send("alice", Draft{Text: "first text"})
		first, err := r.m.Inbox(t.Context(), mRoom, "bob")
		if err != nil {
			t.Fatal(err)
		}
		if change == EntryWithdrawn {
			_, err = r.m.Withdraw(t.Context(), mRoom, "alice", id)
		} else {
			r.level("bob", store.LevelNone) // else the inbox has the message itself, as edited
			_, err = r.m.Replace(t.Context(), mRoom, "alice", id, "second text")
		}
		if err != nil {
			t.Fatal(err)
		}
		r.again("bob")
		if err := r.m.Showed(t.Context(), mRoom, "bob", first.Entries, true); err != nil {
			t.Fatal(err)
		}
		if change == EntryWithdrawn {
			r.again("bob", "withdrawn:")
		} else {
			r.again("bob", "message:second text")
		}
	}
}

func TestAnEditOrAWithdrawalOfConfirmedMailIsTold(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.level("bob", store.LevelAll)
	a, b := r.send("alice", Draft{Text: "one"}), r.send("alice", Draft{Text: "two"})
	r.read("bob")
	r.again("bob")
	if _, err := r.m.Replace(t.Context(), mRoom, "alice", a, "one, edited"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.Withdraw(t.Context(), mRoom, "alice", b); err != nil {
		t.Fatal(err)
	}
	r.again("bob", "replaced:one, edited", "withdrawn:")
	r.read("bob")
	r.again("bob")
}

func TestAReplyConfirmsItsParentForTheNextRead(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.level("bob", store.LevelAddressed)
	id := r.send("alice", Draft{To: r.to("bob"), Text: "a question"})
	if got := r.inbox("bob"); len(got) != 1 {
		t.Fatalf("inbox %q", kinds(got))
	}
	r.send("bob", Draft{ReplyTo: id, To: r.to("alice"), Text: "an answer"})
	r.again("bob")
	if _, err := r.m.Replace(t.Context(), mRoom, "alice", id, "a question, edited"); err != nil {
		t.Fatal(err)
	}
	r.again("bob", "replaced:a question, edited")
}

// A receipt of only the start of a text decides nothing: the message stays among
// what a walk reads, and what happens to it later is told.
func TestAMessageShownOnlyInPartIsNeverSkipped(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"", EntryReplaced, EntryWithdrawn} {
		e := newCut(t)
		again := func(what string, want ...string) {
			t.Helper()
			for range 2 { // the second walk skips what the first settled
				got := lookAgain(t, e.s.m, e.s.local, "bob")
				if len(got) != len(want) || len(got) == 1 && got[0].Kind != want[0] {
					t.Fatalf("%s: %q, want %q", what, kinds(got), want)
				}
			}
		}
		again("cut", EntryMessage)
		e.seen(e.id)
		again("a refused seen", EntryMessage)
		e.send(SendInput{Agent: e.bob, Text: "answer", ReplyTo: e.id})
		again("a reply", EntryMessage)
		e.level(e.bob, "", store.LevelNone)
		again("the lowest level", EntryMessage)
		if _, err := e.s.Thread(t.Context(), e.bob, e.id, ""); err != nil {
			t.Fatal(err)
		}
		again("given whole, not reported", EntryMessage)
		switch change {
		case EntryReplaced:
			e.send(SendInput{Agent: e.alice, Replaces: e.id, Text: "edited"})
			again("edited", EntryMessage)
		case EntryWithdrawn:
			e.send(SendInput{Agent: e.alice, Replaces: e.id})
			again("withdrawn", EntryWithdrawn)
		default:
			if r := e.seen(e.id); !r.Confirmed {
				t.Fatalf("%+v", r)
			}
			again("reported")
		}
	}
}

// The clock ends a text that is still missing only until it is set right, and
// then the text may come and say that the post is for everyone.
func TestAnAnnouncementWhoseTextComesAfterAWrongClockIsShown(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.level("bob", store.LevelAddressed)
	rec, err := core.NewRecord(remoteKey("lead"), core.RecordFields{Room: mRoom, Epoch: "00000000000000f1", Seq: 1,
		Kind: core.KindMessage, Agent: "lead", Created: r.now, Text: "@everyone late"})
	if err != nil {
		t.Fatal(err)
	}
	put := func(rec *core.Record, want store.Outcome) {
		t.Helper()
		v, err := rec.Verified(testKeys)
		if err != nil {
			t.Fatal(err)
		}
		if out, err := r.st.PutRecord(t.Context(), v, store.PutOpts{Now: r.now, MayRead: true}); err != nil || out != want {
			t.Fatalf("put: %s %v", out, err)
		}
	}
	put(rec.WithoutBody(), store.OutcomeStored)
	now := r.now
	r.now = now.Add(store.Retention)
	r.again("bob")
	r.now = now
	put(rec, store.OutcomeRepaired)
	r.again("bob", "message:@everyone late")
}

func TestManyPollsOfASilentRoomLoadItOnce(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.level("bob", store.LevelAddressed)
	r.send("alice", Draft{Text: "kept out"})
	silent := func() (n int64) {
		t.Helper()
		if err := r.m.readView(t.Context(), mRoom, func(v *roomView) error { n = v.mail.silentAt(v.rd, "bob", mRoom); return nil }); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for i := range 4 {
		if _, err := r.m.Inbox(t.Context(), mRoom, "bob"); err != nil {
			t.Fatal(err)
		}
		if _, _, err := r.m.summarizeInbox(t.Context(), mRoom, "bob", nil, nil, nil); err != nil {
			t.Fatal(err)
		}
		if n := silent(); n != 1 {
			t.Fatalf("after %d polls the room is known silent at %d, want 1", i+1, n)
		}
	}
}

// The clock alone ends a text or a post, and gives it back when it is set back.
func TestWhatOnlyTheClockEndedComesBackWithTheClock(t *testing.T) {
	t.Parallel()
	for _, age := range []time.Duration{RoomWideFor, store.Retention} {
		r := newRig(t)
		r.level("bob", store.LevelAddressed)
		root := r.send("alice", Draft{To: r.to("carol"), Text: "root"})
		d := Draft{Text: "@everyone news"}
		if age == store.Retention {
			d.ReplyTo, d.Everyone = root, true // a reply does not lapse
		}
		r.send("alice", d)
		r.send("alice", Draft{Text: "kept out"})
		now := r.now
		r.now = now.Add(age)
		r.again("bob")
		r.again("bob")
		r.now = now
		r.again("bob", "message:@everyone news")
	}
}

func TestHistoryPermissionTakenAndGivenIsDecidedAgain(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.level("bob", store.LevelAddressed)
	r.send("alice", Draft{Text: "kept out"})
	r.send("alice", Draft{To: r.to("bob"), Text: "for bob"})
	r.again("bob", "message:for bob")
	for _, acc := range []store.TextAccess{store.TextHidden, store.TextReadable, store.TextUndecided} {
		_, err := r.st.ApplyLog(t.Context(), store.LogBatch{Room: mRoom, Gen: 1, Now: r.now, Access: func(*store.Reader) (store.Access, error) {
			return store.Access{Readable: func(string, core.RecordFields, string) (store.TextAccess, error) { return acc, nil }}, nil
		}})
		if err != nil {
			t.Fatal(err)
		}
		r.again("bob")
	}
}

func TestARoomJoinedAgainStartsWithAnEmptyIndex(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	room := a.create("team")
	a.register("alice")
	a.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	b.register("bob")
	take := func() {
		b.pin(room, a)
		b.pull(room, a)
		for _, r := range a.records(room) {
			b.take(r)
		}
	}
	take()
	if err := b.m.SetLevel(t.Context(), room, "bob", store.LevelNone); err != nil {
		t.Fatal(err)
	}
	a.send(room, "alice", "hello")
	for _, r := range a.records(room) {
		b.take(r)
	}
	wantKinds(t, lookAgain(t, b.m, room, "bob"))
	old := b.m.mail.rooms[mailKey{"bob", room}]
	for k := range old.streams {
		old.note(k, 1, false) // as if another record had stood there: a fork can be kept the other way round
	}
	if err := b.r.Leave(t.Context(), room); err != nil {
		t.Fatal(err)
	}
	wantKinds(t, lookAgain(t, b.m, room, "bob"))
	take() // the level went with the room
	wantKinds(t, lookAgain(t, b.m, room, "bob"), "message:hello")
}

// Seen walks with confirmations that a failed commit takes back.
func TestAWalkBeforeACommitMarksNothingIdle(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.level("bob", store.LevelAll)
	r.send("alice", Draft{Text: "unread"})
	es := r.inbox("bob")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err := r.st.Seen(ctx, "bob", mRoom, func(rd *store.Reader) (store.SeenPlan, error) {
		v := r.m.newView(rd, mRoom, r.now)
		if err := v.load(); err != nil {
			return store.SeenPlan{}, err
		}
		g, err := v.agent("bob")
		if err != nil {
			return store.SeenPlan{}, err
		}
		g.confirm(store.Read{Key: es[0].Key, Version: es[0].Version, Msg: es[0].ID})
		if _, _, err := v.walk(g, "bob", nil); err != nil {
			return store.SeenPlan{}, err
		}
		return store.SeenPlan{}, context.Canceled
	})
	if err == nil {
		t.Fatal("the transaction should have failed")
	}
	r.again("bob", "message:unread")
}

// held is what the index really takes, by what is allocated.
func (x *mailIndex) held() (n int) {
	for _, m := range x.rooms {
		n += roomMailSize
		for _, s := range m.streams {
			n += streamMailSize + mailWordSize*cap(s.words)
		}
	}
	return n
}

func TestTheIndexStaysInItsLimitWhileItGrows(t *testing.T) {
	t.Parallel()
	var x mailIndex
	check := func(what string) {
		t.Helper()
		if held := x.held(); held != x.size || held > mailIndexMax {
			t.Fatalf("%s: %d bytes held, %d counted, at most %d", what, held, x.size, mailIndexMax)
		}
	}
	const step = 64 * 1024 // positions, for 16 KB
	last := &roomMail{}
	for room := range 6 { // each up to a megabyte in several streams
		last = &roomMail{index: &x, gen: 1, streams: map[streamKey]*streamMail{}}
		x.put(mailKey{"bob", fmt.Sprint(room)}, last)
		for i := range int64(48) {
			k := streamKey{"author", fmt.Sprint(i % 3)}
			last.note(k, 1+i/3*step, i%2 == 0)
			check(fmt.Sprintf("room %d, note %d", room, i))
			if last.next(k, 1+i/3*step, false) != 2+i/3*step {
				t.Fatalf("room %d, note %d was not kept", room, i)
			}
		}
	}
	// One room does not pass the limit alone, and forgets nothing it knows.
	k := streamKey{"another", "epoch"}
	last.note(k, 1, false)
	last.note(k, 64*mailIndexMax, false)
	check("a far position")
	if last.next(k, 1, false) != 2 || last.next(k, 64*mailIndexMax, false) != 64*mailIndexMax {
		t.Fatal("the far position was kept, or the near one lost")
	}
}

func TestADefaultLevelChangeIsDecidedAgain(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	e.level(bob, "", store.LevelNone)
	e.send(SendInput{Agent: alice, Text: "muted"})
	wantKinds(t, lookAgain(t, e.s.m, e.s.local, "bob"))
	e.level(bob, "", store.LevelAll)
	wantKinds(t, lookAgain(t, e.s.m, e.s.local, "bob"))
	e.send(SendInput{Agent: alice, Text: "a post"})
	wantKinds(t, lookAgain(t, e.s.m, e.s.local, "bob"), "message:a post")
}

func TestAStreamReadFromFarInTakesNoSpaceForWhatIsBefore(t *testing.T) {
	t.Parallel()
	x := new(mailIndex)
	m := &roomMail{index: x, gen: 1, streams: map[streamKey]*streamMail{}}
	x.put(mailKey{"bob", "room"}, m)
	k := streamKey{"author", "epoch"}
	const far = 1 << 40
	for n := int64(far); n < far+1000; n++ {
		m.note(k, n, false)
	}
	if x.size > 1024 || m.next(k, far, false) != far+1000 || m.next(k, far-1, false) != far-1 {
		t.Fatalf("%d bytes for 1000 positions; next %d, %d", x.size, m.next(k, far, false), m.next(k, far-1, false))
	}
	// An older position, as a look for skipped mail reads it, extends it down.
	m.note(k, far-500, true)
	if m.next(k, far-500, false) != far-499 || m.next(k, far-500, true) != far-500 || m.next(k, far, false) != far+1000 || x.size != x.held() {
		t.Fatalf("after an older position: next %d, %d; %d bytes counted, %d held", m.next(k, far-500, false), m.next(k, far, false), x.size, x.held())
	}
}

func TestTheIndexSkipsExactlyTheDecidedPositions(t *testing.T) {
	t.Parallel()
	k := streamKey{"author", "epoch"}
	m := &roomMail{index: new(mailIndex), streams: map[streamKey]*streamMail{}}
	if m.next(k, 5, false) != 5 {
		t.Fatal("skipped in an unknown stream")
	}
	for n := int64(1); n <= 200; n++ {
		if n != 64 && n != 130 {
			m.note(k, n, n%3 == 0)
		}
	}
	for _, c := range [][2]int64{{1, 64}, {64, 64}, {65, 130}, {131, 201}, {201, 201}, {900, 900}} {
		if got := m.next(k, c[0], false); got != c[1] {
			t.Errorf("next(%d) = %d, want %d", c[0], got, c[1])
		}
	}
	if got := m.batch(k, 64, 500, false); !reflect.DeepEqual(got[:3], []int64{64, 130, 201}) || len(got) != walkBatch {
		t.Errorf("batch %v", got)
	}
	if m.next(k, 1, true) != 3 || m.next(k, 65, true) != 66 {
		t.Error("the idle positions were skipped")
	}
}

// What an empty inbox says of the mail left out is counted once, and again
// after everything that can change it.
func TestTheCountOfMailLeftOutIsKeptUntilSomethingChangesIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	var decoded atomic.Int64
	r.m.keepHook = func() { decoded.Add(1) }
	count := func(want int, again bool) {
		t.Helper()
		decoded.Store(0)
		n, err := r.m.countSkipped(t.Context(), mRoom, "bob")
		if err != nil || n != want {
			t.Fatalf("counted %d (%v), want %d", n, err, want)
		}
		if again != (decoded.Load() > 0) {
			t.Fatalf("read %d records", decoded.Load())
		}
	}
	r.level("bob", store.LevelAddressed)
	first := r.send("alice", Draft{Text: "one"})
	r.send("alice", Draft{Text: "two"})
	count(2, true)
	count(2, false)
	r.send("alice", Draft{Text: "three"})
	count(3, true)
	count(3, false)
	if _, err := r.m.Withdraw(t.Context(), mRoom, "alice", first); err != nil {
		t.Fatal(err)
	}
	count(2, true)
	r.level("bob", store.LevelNone) // no record comes with it
	count(2, true)
	count(2, false)
	r.level("bob", store.LevelAddressed)
	r.send("alice", Draft{Text: "four"})
	count(3, true)
	r.now = r.now.Add(store.Retention)
	count(0, true)
	count(0, true) // the clock may be set back until a pruning pass
	r.now = r.now.Add(-store.Retention)
	count(3, false) // what was kept before holds again
}

func countLeftOut(t *testing.T, r *rig, want int) {
	t.Helper()
	if n, err := r.m.countSkipped(t.Context(), mRoom, "bob"); err != nil || n != want {
		t.Fatalf("counted %d (%v), want %d", n, err, want)
	}
}

// A cancelled read gives up the database, so the level can change before the
// read publishes its count: that count must not pass for the new level's.
func TestACountOfACancelledReadIsNotTakenForANewerLevel(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.level("bob", store.LevelNone)
	r.send("alice", Draft{Text: "one"})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_ = r.m.readView(ctx, mRoom, func(v *roomView) error {
		size, err := v.rd.RoomSize(mRoom)
		if err != nil {
			t.Fatal(err)
		}
		if err := v.loadForEntries(); err != nil {
			t.Fatal(err)
		}
		g, err := v.agent("bob")
		if err != nil {
			t.Fatal(err)
		}
		cancel()
		if _, err := r.m.st.SetLevels(t.Context(), "bob", []string{mRoom}, store.LevelAll,
			func(*store.Reader, string) ([]string, error) { return nil, nil }); err != nil {
			t.Fatal(err)
		}
		v.noteKeptOut(g, size, 1)
		return nil
	})
	countLeftOut(t, r, 0)
}

// Pruning ends a text for good, also if the clock is then set back.
func TestAPrunedTextLeavesTheCountThoughTheClockIsSetBack(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.level("bob", store.LevelAddressed)
	r.send("alice", Draft{Text: "one"})
	countLeftOut(t, r, 1)
	now := r.now
	r.now = now.Add(store.Retention)
	if err := r.m.Prune(t.Context()); err != nil {
		t.Fatal(err)
	}
	r.now = now
	countLeftOut(t, r, 0)
}
