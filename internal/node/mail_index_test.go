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

// lookAgain reads an inbox as the index has it and as a walk that decides every
// record again has it. They must agree, in what they show and what they wait for.
func lookAgain(t testing.TB, m *Machine, room, agent string) []Entry {
	t.Helper()
	warm, err := m.Inbox(t.Context(), room, agent)
	if err != nil {
		t.Fatal(err)
	}
	known := m.mail.rooms
	m.mail.rooms = nil
	cold, err := m.Inbox(t.Context(), room, agent)
	if err != nil {
		t.Fatal(err)
	}
	m.mail.rooms = known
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
	for _, s := range b.m.mail.rooms[mailKey{"bob", room}].streams {
		s.never.set(1) // as if another record had stood there: a fork can be kept the other way round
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

func TestTheIndexIsBoundedAndCountsWhatItHolds(t *testing.T) {
	t.Parallel()
	var x mailIndex
	k := streamKey{"author", "epoch"}
	add := func(i int, n int64) {
		m := &roomMail{gen: 1, streams: map[streamKey]*streamMail{}}
		m.at(k).never.set(n)
		x.keep(mailKey{"bob", fmt.Sprint(i)}, m)
	}
	const big = 1 << 23 // a megabyte of positions
	for i := range 3 * mailIndexMax >> 20 {
		add(i, big)
		add(i, big) // the same room again replaces what it held
		held := 0
		for _, m := range x.rooms {
			held += mailSize(m)
		}
		if held != x.size || x.size > mailIndexMax || i > 0 && len(x.rooms) == 0 {
			t.Fatalf("after %d rooms: %d bytes held in %d rooms, %d counted, at most %d", i+1, held, len(x.rooms), x.size, mailIndexMax)
		}
	}
}

func TestTheIndexSkipsExactlyTheDecidedPositions(t *testing.T) {
	t.Parallel()
	k := streamKey{"author", "epoch"}
	m := &roomMail{streams: map[streamKey]*streamMail{}}
	if m.next(k, 5, false) != 5 {
		t.Fatal("skipped in an unknown stream")
	}
	for n := int64(1); n <= 200; n++ {
		if n != 64 && n != 130 {
			if n%3 == 0 {
				m.at(k).idle.set(n)
			} else {
				m.at(k).never.set(n)
			}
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
