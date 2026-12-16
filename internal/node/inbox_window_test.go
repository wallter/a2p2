package node

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func BenchmarkInboxWindow(b *testing.B) {
	e := newSurf(b)
	a, reader := e.agent("alice"), e.agent("bob")
	root := e.send(SendInput{Agent: a, Text: "The original question has a long enough parent preview to trim"})
	for i := 1; i < 512; i++ {
		e.send(SendInput{Agent: a, ReplyTo: root.ID, To: []string{reader}, Text: fmt.Sprintf("update %d", i)})
	}
	for _, n := range []int{5, 50, 200} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			for b.Loop() {
				v, err := e.s.Inbox(b.Context(), reader, "", InboxOpts{Limit: n})
				if err != nil || len(v.Entries) != n || v.More != 512-n {
					b.Fatalf("got %d + %d, %v", len(v.Entries), v.More, err)
				}
			}
		})
	}
}

// Compare with the full walk before any filtering, room merging or sizing.
func TestInboxWindowMatchesFullRead(t *testing.T) {
	e := newSurf(t)
	ctx := t.Context()
	a, b, reader := e.agent("alice"), e.agent("ben"), e.agent("reader")
	room, err := e.s.CreateRoom(ctx, "other")
	if err != nil {
		t.Fatal(err)
	}
	rooms := []string{room.ID, e.s.local}
	var ids []string
	for i := range 48 {
		in := SendInput{Agent: []string{a, a, b, b}[i%4], Room: rooms[i%2], To: []string{reader}, Text: fmt.Sprintf("%s item %d", []string{"note", "\u3000ready:", "ready"}[i%3], i)}
		if i >= 2 {
			in.ReplyTo = ids[i%2]
		}
		ids = append(ids, e.send(in).ID)
	}
	e.send(SendInput{Agent: a, Room: room.ID, Replaces: ids[4], Text: "ready: revised"})
	e.send(SendInput{Agent: b, Room: room.ID, Replaces: ids[6]})
	receipts := map[string]string{}
	for _, o := range []InboxOpts{
		{Limit: 1}, {Limit: 3, First: []string{"ready"}}, {Limit: 7, From: []string{a}, After: ids[3]},
		{Limit: 10, MaxBytes: 512, Size: func(v InboxView) int { return 200*len(v.Entries) + v.More }},
		{Limit: 5, First: []string{"none"}}, {Limit: MaxInboxLimit},
	} {
		full, err := e.s.inbox(ctx, "reader", "", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		f, err := e.s.filter(ctx, o, "")
		if err != nil {
			t.Fatal(err)
		}
		full.Entries = f.narrow(full.Entries, nil)
		want, err := e.s.pageOf(ctx, o, full, o.Limit, false)
		if err != nil {
			t.Fatal(err)
		}
		got, err := e.s.Inbox(ctx, reader, "", o)
		if err != nil || got.More != want.More || !slices.EqualFunc(got.Entries, want.Entries, func(a, b Entry) bool { return reflect.DeepEqual(a, b) }) {
			t.Fatalf("%+v: got %d + %d, want %d + %d, err %v", o, len(got.Entries), got.More, len(want.Entries), want.More, err)
		}
		for _, m := range want.Entries {
			receipts[m.Key] = m.Version
		}
		err = e.st.View(ctx, func(rd *store.Reader) error {
			seen := map[string]string{}
			for _, id := range rooms {
				got, err := rd.Receipts("reader", id)
				if err != nil {
					return err
				}
				maps.Copy(seen, got)
			}
			if !maps.Equal(seen, receipts) {
				return fmt.Errorf("after %+v: got %d receipts, want %d", o, len(seen), len(receipts))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestInboxWindowKeepsOldestAndAllMachineKeys(t *testing.T) {
	w := newInboxWindow(inboxFilter{first: []string{"ready"}}, 3)
	var es []Entry
	for i := 100; i > 0; i-- {
		es = w.add(es, Entry{Kind: EntryMessage, Text: "ready", Created: time.Unix(int64(i), 0), Seq: int64(i), FromNode: fmt.Sprint(i)})
		if len(es) >= 2*w.limit {
			t.Fatal("kept a full extra batch")
		}
	}
	es = w.add(es, Entry{Kind: EntryMessage, Text: "skip", To: []core.Addressee{{Node: "filtered"}}})
	es = w.trim(es)
	if len(es) != 3 || es[0].Seq != 1 || es[1].Seq != 2 || es[2].Seq != 3 || w.more != 97 || !w.nodes["100"] || !w.nodes["filtered"] {
		t.Fatalf("kept %d + %d, keys %d", len(es), w.more, len(w.nodes))
	}
}

// A person switches between a busy room and a quiet one. The sidebar
// always counts the backlog, but only the selected room needs message details.
func BenchmarkPageInboxBacklog(b *testing.B) {
	e := newSurf(b)
	a := e.agent("alice")
	quiet, err := e.s.CreateRoom(b.Context(), "quiet")
	if err != nil {
		b.Fatal(err)
	}
	for range 512 {
		e.send(SendInput{Agent: a, Text: "Update"})
	}
	e.send(SendInput{Agent: a, Room: quiet.ID, Text: "Ready"})
	for _, tc := range []struct {
		name, room string
		size       int
	}{{"busy", e.s.local, MaxInboxLimit}, {"quiet", quiet.ID, 1}} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				page, err := e.s.PageInbox(b.Context(), tc.room)
				if err != nil || len(page.Entries) != tc.size || page.Counts[e.s.local] != 512 || page.Counts[quiet.ID] != 1 {
					b.Fatalf("got %d entries, counts %v, %v", len(page.Entries), page.Counts, err)
				}
			}
		})
	}
}

func TestPageInboxMatchesFullRead(t *testing.T) {
	e := newSurf(t)
	ctx := t.Context()
	a := e.agent("alice")
	quiet, err := e.s.CreateRoom(ctx, "quiet")
	if err != nil {
		t.Fatal(err)
	}
	for _, room := range []string{e.s.local, quiet.ID} {
		root := e.send(SendInput{Agent: a, Room: room, Text: "Original discussion"})
		e.send(SendInput{Agent: a, Room: room, Text: "Choose", Choices: []string{"yes", "no"}})
		if room == e.s.local {
			for range 2*MaxInboxLimit + 1 {
				e.send(SendInput{Agent: a, Text: "Update"})
			}
		}
		e.send(SendInput{Agent: a, Room: room, ReplyTo: root.ID, To: []string{e.s.HumanID()}, Text: "Reply"})
		q := e.send(SendInput{Agent: a, Room: room, To: []string{e.s.HumanID()}, Text: "Original question"})
		e.send(SendInput{Agent: a, Room: room, Replaces: q.ID, Text: "Revised question"})
	}

	full, err := e.s.inbox(ctx, HumanLabel, "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, room := range []string{e.s.local, quiet.ID} {
		want := PageInboxView{Counts: map[string]int{}, Waiting: len(full.Waiting)}
		for _, m := range full.Entries {
			if e.s.forPerson(m) {
				want.Questions = append(want.Questions, m)
				continue
			}
			want.Counts[m.Room]++
			if m.Room == room && len(want.Entries) < MaxInboxLimit {
				want.Entries = append(want.Entries, m)
			}
		}
		got, err := e.s.PageInbox(ctx, room)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("room %s: got %d ordinary, %d pending, %v; want %d ordinary, %d pending, %v with identical details; err %v",
				room, len(got.Entries), len(got.Questions), got.Counts, len(want.Entries), len(want.Questions), want.Counts, err)
		}
	}
}

func TestInboxWindowCountsLaterItemsButKeepsEarlierOnesAcrossRooms(t *testing.T) {
	w := newInboxWindow(inboxFilter{}, 3)
	var all []Entry
	for _, seqs := range [][]int64{{9, 7, 8, 10, 11}, {20, 6, 4, 5}, {12, 1, 3, 2}} {
		var room []Entry
		for _, seq := range seqs {
			room = w.add(room, Entry{Seq: seq, FromNode: "alice", To: []core.Addressee{{Node: fmt.Sprint(seq)}}})
		}
		if len(all) == 0 && len(room) != w.limit {
			t.Fatal("later entries grew a full page")
		}
		all = w.merge(all, w.trim(room))
	}
	sortEntries(all)
	if len(all) != 3 || all[0].Seq != 1 || all[1].Seq != 2 || all[2].Seq != 3 || w.more != 10 || len(w.nodes) != 14 {
		t.Fatalf("got %d entries, %d more, %d machine keys", len(all), w.more, len(w.nodes))
	}
}

func TestConsoleWindowCountsOffRoomMachineKeys(t *testing.T) {
	e := newSurf(t)
	w := newInboxWindow(inboxFilter{}, MaxInboxLimit)
	w.page = &pageWindow{room: e.s.local, forPerson: e.s.forPerson, counts: make(map[string]int)}
	left, right := "12345678a", "12345678b"
	entries := w.add(nil, Entry{Room: e.s.local, FromNode: left, From: "alice@12345678", Kind: EntryMessage})
	entries = w.add(entries, Entry{Room: "other", FromNode: "bob", To: []core.Addressee{{Node: right}}, Kind: EntryMessage})
	if err := e.s.labelEntries(t.Context(), slices.Collect(maps.Keys(w.nodes)), entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || !entries[0].IDShared || entries[0].From != "alice@"+left || w.page.counts["other"] != 1 {
		t.Fatal("off-room recipient did not disambiguate the selected author")
	}
}

// Include the room walk's selection and ordering work, without store I/O.
func BenchmarkMarkedWindow(b *testing.B) {
	for _, n := range []int{512, MaxReportedKeys + 1} {
		es := make([]Entry, n)
		for i := range es {
			key := fmt.Sprint(i)
			es[i] = Entry{Kind: EntryMessage, Key: key, Record: key, Seq: int64(i)}
		}
		w := newInboxWindow(inboxFilter{mark: true}, 1)
		var preview []Entry
		for _, e := range es {
			preview = w.add(preview, e)
		}
		prior := w.report().nextSet(w.counted, true)
		for _, order := range []string{"ordered", "reverse"} {
			b.Run(fmt.Sprintf("%d/%s", n, order), func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					w := newInboxWindow(inboxFilter{mark: true}, 1)
					w.prior = prior
					var preview []Entry
					for _, e := range es {
						preview = w.add(preview, e)
					}
					if r := w.report(); r.count != 0 {
						b.Fatal(r.count)
					}
				}
			})
			slices.Reverse(es)
		}
	}
}

func TestQuietMarkedWindowKeepsPriorWithoutSorting(t *testing.T) {
	a := Entry{Kind: EntryMessage, Key: "a", Record: "a", Seq: 1}
	b := Entry{Kind: EntryMessage, Key: "b", Record: "b", Seq: 2}
	items := []waitItem{testWaitItem(a.Key, ""), testWaitItem(b.Key, "")}
	prior := waitReport{count: 2}.nextSet(items, true)
	w := newInboxWindow(inboxFilter{mark: true}, 1)
	w.prior = prior
	preview := w.add(nil, b)
	preview = w.add(preview, a)
	r := w.report()
	if len(preview) != 0 || r.count != 0 || r.prior != prior {
		t.Fatalf("quiet scan lost its mark or reported known mail: %+v", r)
	}
	if len(w.counted) != 2 || w.counted[0].position.record != b.Key {
		t.Fatal("quiet scan should leave matches in walk order")
	}
}

func TestOverflowMarkRecognizesReorderedBacklog(t *testing.T) {
	old := MaxReportedKeys
	MaxReportedKeys = 1
	t.Cleanup(func() { MaxReportedKeys = old })

	a := Entry{Kind: EntryMessage, Key: "a", Record: "a", Seq: 1}
	b := Entry{Kind: EntryMessage, Key: "b", Record: "b", Seq: 2}
	first := newInboxWindow(inboxFilter{mark: true}, 1)
	first.add(first.add(nil, a), b)
	prior := first.report().nextSet(first.counted, true)

	w := newInboxWindow(inboxFilter{mark: true}, 1)
	w.prior = prior
	preview := w.add(w.add(nil, b), a)
	if len(preview) != 1 || preview[0].Key != a.Key {
		t.Fatal("expected the evicted ID to be a candidate")
	}
	if r := w.report(); r.count != 0 || r.fp == "" || r.fp != prior.fp {
		t.Fatalf("reordered backlog did not match the prior fingerprint: %+v", r)
	}
}

func TestMarkedDrainAfterOverflow(t *testing.T) {
	items := waitBacklog(MaxReportedKeys + 1)
	prior := waitReport{count: len(items)}.nextSet(items, true)
	w := inboxWindow{prior: prior}
	last := len(items) - 1
	if w.track(items[last]) {
		t.Fatal("retained message counted as new")
	}
	if cap(w.counted) >= len(prior.order) {
		t.Fatalf("one retained match reserved %d items", cap(w.counted))
	}
	// The evicted message might still appear later in the walk.
	for _, item := range items[:last] {
		w.track(item)
	}
	if r := w.report(); r.count != 0 || r.fp != prior.fp {
		t.Fatal("reordered overflow triggered a duplicate wake")
	}

	w = inboxWindow{prior: prior}
	if !w.track(items[0]) {
		t.Fatal("evicted message missing from candidates")
	}
	if cap(w.counted) < len(items) {
		t.Fatalf("evicted first match reserved only %d items", cap(w.counted))
	}
}

// BenchmarkMarkedDrain includes a quiet suffix, new mail after catch-up,
// and a full backlog in both scan orders. Measure just the signal path.
func BenchmarkMarkedDrain(b *testing.B) {
	items := make([]waitItem, MaxReportedKeys+1)
	for i := range items {
		key := fmt.Sprintf("%064x", i)
		items[i] = waitItem{entryPosition{seq: int64(i), record: key}, key}
	}
	n := len(items) - 1
	prior := waitReport{count: n}.nextSet(items[:n], true)
	overflow := waitReport{count: len(items)}.nextSet(items, true)
	fresh := slices.Clone(items[:n])
	for i := range fresh {
		fresh[i].version = "edited"
	}
	reverse := slices.Clone(items[:n])
	slices.Reverse(reverse)
	for _, tc := range []struct {
		name  string
		mark  *reportedSet
		scan  []waitItem
		fresh int
	}{
		{"last", prior, items[n-1 : n], 0},
		{"fresh", prior, items[n:], 1},
		{"tail", prior, items[n-8:], 1},
		{"half", prior, items[n/2 : n], 0},
		{"all-edited", prior, fresh, n},
		{"all", prior, items[:n], 0},
		{"reverse", prior, reverse, 0},
		{"plus-one", prior, items, 1},
		{"overflow-last", overflow, items[n:], 0},
		{"overflow-tail", overflow, items[n-8:], 0},
		{"overflow-all", overflow, items, 0},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				w := inboxWindow{prior: tc.mark}
				for _, item := range tc.scan {
					w.track(item)
				}
				if got := w.report().count; got != tc.fresh {
					b.Fatal(got)
				}
			}
		})
	}
}

// A late item can be the first match visited across rooms. Its position
// in the prior mark can size the slice but must never restrict the scan.
func TestMarkedDrainKeepsEarlierMatchesAndEdits(t *testing.T) {
	items := make([]waitItem, 128)
	for i := range items {
		id := fmt.Sprintf("%03d", i)
		// Same timestamp, author and sequence after a restore. Only the
		// signed record ID breaks the tie.
		items[i] = testWaitItem(id, id)
	}
	last := len(items) - 1
	prior := waitReport{count: len(items)}.nextSet(items, true)
	w := inboxWindow{prior: prior}
	if w.track(items[last]) || cap(w.counted) >= len(items) {
		t.Fatalf("one known match reserved %d items", cap(w.counted))
	}
	items[3].version = "changed"
	for i := last - 1; i >= 0; i-- {
		if w.track(items[i]) != (i == 3) {
			t.Fatalf("wrong candidate at %d", i)
		}
	}
	report := w.report()
	if report.count != 1 || !slices.Equal(w.counted, items) || report.batch(w.counted) != fingerprint(items) {
		t.Fatalf("reordered scan reported %d matches", report.count)
	}
	next := report.nextSet(w.counted, true)
	if next.order[last] != reportedID(&items[3]) {
		t.Fatal("the edit must be the newest addition to the mark")
	}
	if again := next.freshOf(items[4:]); again.count != 0 {
		t.Fatalf("draining the batch repeated %d matches", again.count)
	}
}

func TestMarkedDrainChecksVersionsAcrossGaps(t *testing.T) {
	// Exercise both the small list and the indexed mark. Message 4 is
	// already read and message 5 has changed since the previous report.
	for _, size := range []int{8, 128} {
		items := waitBacklog(size)
		prior := waitReport{count: size}.nextSet(items, true)
		w := inboxWindow{prior: prior}
		items[5].version = "edited"
		for i := 2; i < size; i++ {
			if i != 4 && w.track(items[i]) != (i == 5) {
				t.Fatalf("size %d: unexpected freshness at %d", size, i)
			}
		}
		r := w.report()
		next := r.nextSet(w.counted, true)
		want := slices.Concat(prior.order[2:4], prior.order[6:], []reportedKV{reportedID(&items[5])})
		if r.count != 1 || !slices.Equal(next.order, want) {
			t.Fatalf("size %d: wrong retained versions after draining and editing", size)
		}
	}
}

func TestMarkedDrainWithLeadingEditAndLateArrival(t *testing.T) {
	items := waitBacklog(32)
	prior := waitReport{count: len(items)}.nextSet(items, true)
	items[8].version = "edited"
	// The last old item first puts the next guess beyond the mark.
	// Starting with the edit instead gives no initial offset.
	for _, start := range []int{31, 8} {
		w := inboxWindow{prior: prior}
		w.track(items[start])
		for i := 8; i < len(items); i++ {
			if i != start {
				w.track(items[i])
			}
		}
		w.track(testWaitItem("later", "new"))
		r := w.report()
		next := r.nextSet(w.counted, true)
		want := slices.Concat(prior.order[9:], []reportedKV{reportedID(&items[8]), {"later", "new"}})
		if r.count != 2 || !slices.Equal(next.order, want) {
			t.Fatalf("first index %d: lost an edit or a new arrival", start)
		}
	}
}

// A reader has confirmed the older half and one new message arrives.
// Include rebuilding the committed set, which must forget drained IDs.
func BenchmarkMarkedDrainCommit(b *testing.B) {
	items := waitBacklog(MaxReportedKeys + 1)
	n := len(items) - 1
	prior := waitReport{count: n}.nextSet(items[:n], true)
	remaining := items[n/2:]
	b.ReportAllocs()
	for b.Loop() {
		w := inboxWindow{prior: prior}
		for _, item := range remaining {
			w.track(item)
		}
		r := w.report()
		if r.count != 1 || len(r.nextSet(w.counted, true).order) != len(remaining) {
			b.Fatal("wrong mark after draining half the inbox")
		}
	}
}
