package node

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// The mailbox and history views must all select the same room,
// even when two stored labels match and the caller passes a display tag.
func TestRoomSelectionAcrossMailboxViews(t *testing.T) {
	e := newSurf(t)
	ctx := t.Context()
	first, err := e.s.CreateRoom(ctx, "ops")
	if err != nil {
		t.Fatal(err)
	}
	second, err := e.s.CreateRoom(ctx, "ops")
	if err != nil {
		t.Fatal(err)
	}
	reader, writer := e.agent("reader"), e.agent("writer")
	if _, err := e.s.Levels(ctx, reader, "ops", store.LevelNone); !isUser(err) {
		t.Fatalf("ambiguous room: %v", err)
	}
	all := e.level(reader, "", "")
	if len(all) != 3 || all[0].Label != LocalLabel {
		t.Fatal(all)
	}
	for _, room := range all {
		if room.Level != store.LevelAll {
			t.Fatalf("ambiguous selection changed %v", room)
		}
	}
	for _, name := range []string{LocalLabel, e.s.local} {
		if ls := e.level(reader, name, ""); !slices.Equal(ls, all[:1]) {
			t.Fatalf("local room %q: %v", name, ls)
		}
	}
	tag := func(id string) string { return "ops#" + roomTag(id) }
	selected := e.level(reader, tag(first.ID), store.LevelNone)
	if len(selected) != 1 || selected[0].Room != first.ID || selected[0].Label != tag(first.ID) {
		t.Fatal(selected)
	}
	for _, id := range []string{first.ID, second.ID} {
		e.send(SendInput{Agent: writer, Room: id, Text: "review", To: []string{reader}})
	}
	if _, err := e.s.History(ctx, reader, "ops", "", 1); !isUser(err) {
		t.Fatalf("ambiguous history: %v", err)
	}
	if _, err := e.s.Search(ctx, reader, "ops", "review", "", 1); !isUser(err) {
		t.Fatalf("ambiguous search: %v", err)
	}
	if es, err := e.s.History(ctx, reader, "", "", 5); err != nil || len(es) != 0 {
		t.Fatalf("empty local history: %+v %v", es, err)
	}
	if es, err := e.s.Search(ctx, reader, tag(first.ID), "review", "", 5); err != nil || len(es) != 1 || es[0].Room != first.ID || es[0].RoomLabel != tag(first.ID) {
		t.Fatalf("tagged search: %+v %v", es, err)
	}
	e.send(SendInput{Agent: writer, Text: "review local"})
	for _, name := range []string{"", LocalLabel, e.s.local, first.ID, tag(first.ID)} {
		wantID, wantLabel := e.s.local, LocalLabel
		if name == first.ID || name == tag(first.ID) {
			wantID, wantLabel = first.ID, tag(first.ID)
		}
		es, err := e.s.History(ctx, reader, name, "", 5)
		if err != nil || len(es) != 1 || es[0].Room != wantID || es[0].RoomLabel != wantLabel {
			t.Fatalf("history %q: %+v %v", name, es, err)
		}
	}
	es, err := e.s.Search(ctx, reader, "", "review", "", 5)
	if err != nil || len(es) != 3 {
		t.Fatalf("all rooms: %+v %v", es, err)
	}
	want := map[string]string{e.s.local: LocalLabel, first.ID: tag(first.ID), second.ID: tag(second.ID)}
	for _, entry := range es {
		if entry.RoomLabel != want[entry.Room] {
			t.Fatalf("search label: %+v", entry)
		}
		delete(want, entry.Room)
	}
	if len(want) != 0 {
		t.Fatalf("missing rooms: %v", want)
	}
	for _, name := range []string{"", LocalLabel, e.s.local, second.ID, tag(second.ID)} {
		want := map[string]string{e.s.local: LocalLabel, second.ID: tag(second.ID)}
		switch name {
		case LocalLabel, e.s.local:
			delete(want, second.ID)
		case second.ID, tag(second.ID):
			delete(want, e.s.local)
		}
		v, err := e.s.Inbox(ctx, reader, name, InboxOpts{})
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range v.Entries {
			if label, ok := want[entry.Room]; !ok || label != entry.RoomLabel {
				t.Fatalf("inbox %q: unexpected room %q label %q", name, entry.Room, entry.RoomLabel)
			}
			delete(want, entry.Room)
		}
		if len(want) != 0 {
			t.Fatalf("inbox %q missing rooms: %v", name, want)
		}
	}
	for _, name := range []string{second.ID, tag(second.ID)} {
		u, err := e.s.Unread(ctx, reader, name, true)
		if err != nil || len(u.Rooms) != 1 || u.Rooms[0].Label != tag(second.ID) || u.Rooms[0].Room != second.ID || u.Count != 1 {
			t.Fatalf("unread %q: %+v %v", name, u, err)
		}
	}
	for _, name := range []string{first.ID, tag(first.ID)} {
		es, err := e.s.Skipped(ctx, reader, name, "", 1)
		if err != nil || len(es) != 1 || es[0].Room != first.ID || es[0].RoomLabel != tag(first.ID) {
			t.Fatalf("skipped %q: %+v %v", name, es, err)
		}
	}
}

// Each room supplies an oldest-first list. Compare paging across rooms
// with sorting the full union, including a boundary in another room.
func TestSkippedRoomPagesMatchSortedUnion(t *testing.T) {
	e := newSurf(t)
	ctx := t.Context()
	rooms := []string{e.s.local}
	for range 2 {
		r, err := e.s.CreateRoom(ctx, "ops")
		if err != nil {
			t.Fatal(err)
		}
		rooms = append(rooms, r.ID)
	}
	if _, err := e.s.CreateRoom(ctx, "quiet"); err != nil {
		t.Fatal(err)
	}
	reader, writer := e.agent("reader"), e.agent("writer")
	e.level(reader, "", store.LevelNone)
	// Each busy room contributes more than three pages.
	for i := range 39 {
		e.send(SendInput{Agent: writer, Room: rooms[i%len(rooms)], Text: fmt.Sprint(i)})
	}
	var all []Entry
	for _, room := range rooms {
		es, err := e.s.m.Skipped(ctx, room, "reader")
		if err != nil || len(es) != 13 {
			t.Fatalf("room %s: %d skipped, %v", room, len(es), err)
		}
		all = append(all, es...)
	}
	sortEntries(all)
	var before string
	for end := len(all); end > 0; {
		start := max(0, end-4)
		page, err := e.s.Skipped(ctx, reader, "", before, 4)
		if err != nil || !slices.Equal(ids(page), ids(all[start:end])) {
			t.Fatalf("before %q: %v, want %v, %v", before, ids(page), ids(all[start:end]), err)
		}
		for _, entry := range page {
			want := LocalLabel
			if entry.Room != e.s.local {
				want = "ops#" + roomTag(entry.Room)
			}
			if !entry.Skipped || entry.RoomLabel != want {
				t.Fatalf("entry %s: skipped=%v label=%q, want %q", entry.ID, entry.Skipped, entry.RoomLabel, want)
			}
		}
		before, end = page[0].ID, start
	}
	if page, err := e.s.Skipped(ctx, reader, "", before, 4); err != nil || len(page) != 0 {
		t.Fatalf("before oldest %q: %v, want empty page, %v", before, ids(page), err)
	}
}

func BenchmarkNamedRoomRead(b *testing.B) {
	e := newSurf(b)
	ctx := b.Context()
	for i := range 16 {
		if _, err := e.s.CreateRoom(ctx, fmt.Sprintf("room-%d", i)); err != nil {
			b.Fatal(err)
		}
	}
	reader := e.agent("reader")
	b.Run("levels", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if rs, err := e.s.Levels(ctx, reader, "room-7", ""); err != nil || len(rs) != 1 {
				b.Fatal(rs, err)
			}
		}
	})
	b.Run("local", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if u, err := e.s.Unread(ctx, reader, LocalLabel, false); err != nil || u.Count != 0 {
				b.Fatal(u, err)
			}
		}
	})
	b.Run("unread", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if u, err := e.s.Unread(ctx, reader, "room-7", false); err != nil || u.Count != 0 {
				b.Fatal(u, err)
			}
		}
	})
}

func BenchmarkLocalInboxWithOtherRooms(b *testing.B) {
	e := newSurf(b)
	ctx := b.Context()
	for i := range 15 {
		if _, err := e.s.CreateRoom(ctx, fmt.Sprintf("room-%d", i)); err != nil {
			b.Fatal(err)
		}
	}
	reader := e.agent("reader")
	e.send(SendInput{Agent: e.agent("writer"), Text: "ready", To: []string{reader}})
	b.ReportAllocs()
	for b.Loop() {
		v, err := e.s.Inbox(ctx, reader, LocalLabel, InboxOpts{})
		if err != nil || len(v.Entries) != 1 || v.Entries[0].RoomLabel != LocalLabel {
			b.Fatalf("local inbox: %v, %v", v.Entries, err)
		}
	}
}

func BenchmarkSkippedPage(b *testing.B) {
	e := newSurf(b)
	reader, writer := e.agent("reader"), e.agent("writer")
	e.level(reader, "", store.LevelNone)
	var middle string
	for i := range 256 {
		id := e.send(SendInput{Agent: writer, Text: fmt.Sprint(i)}).ID
		if i == 128 {
			middle = id
		}
	}
	for _, before := range []string{"", middle} {
		name := "latest"
		if before != "" {
			name = "older"
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				es, err := e.s.skipped(b.Context(), "reader", ViewOpts{Room: LocalLabel, Before: before, Limit: 10})
				if err != nil || len(es) != 10 {
					b.Fatal(len(es), err)
				}
			}
		})
	}
}

// A restart opens a second stream. Its timestamps interleave with the
// first stream, so neither scan order nor edit time determines a page.
func TestSkippedPagesUseOriginalPositionAcrossEdits(t *testing.T) {
	e := newSurf(t)
	base := time.Now().Add(-time.Minute)
	now := base
	e.now = func() time.Time { return now }
	e.restart()
	reader, writer := e.agent("reader"), e.agent("writer")
	e.level(reader, "", store.LevelNone)
	var id [9]string
	for _, n := range []int{1, 3, 5, 7, 2, 4, 6, 8} {
		now = base.Add(time.Duration(n) * time.Second)
		if n == 2 {
			e.restart()
		}
		id[n] = e.send(SendInput{Agent: writer, Text: fmt.Sprint(n)}).ID
	}
	now = base.Add(9 * time.Second)
	e.send(SendInput{Agent: writer, Replaces: id[5], Text: "edited"})
	e.send(SendInput{Agent: writer, Replaces: id[7]})
	var before string
	for _, want := range [][]string{{id[6], id[8]}, {id[4], id[5]}, {id[2], id[3]}, {id[1]}} {
		page, err := e.s.Skipped(t.Context(), reader, LocalLabel, before, 2)
		if err != nil || !slices.Equal(ids(page), want) {
			t.Fatalf("before %q: %v, want %v, %v", before, ids(page), want, err)
		}
		for _, entry := range page {
			if entry.ID == id[5] && entry.Text != "edited" {
				t.Fatalf("got stale text %q", entry.Text)
			}
		}
		before = page[0].ID
	}
}

func BenchmarkHistoryRoomSelection(b *testing.B) {
	e := newSurf(b)
	ctx := b.Context()
	writer := e.agent("writer")
	e.send(SendInput{Agent: writer, Text: "progress"})
	for i := range 32 {
		r, err := e.s.CreateRoom(ctx, fmt.Sprintf("project-%d", i))
		if err != nil {
			b.Fatal(err)
		}
		if i == 7 {
			e.send(SendInput{Agent: writer, Room: r.ID, Text: "progress"})
		}
	}
	for _, tc := range []struct {
		name, room string
		count      int
	}{
		{"local", "", 1}, {"named", "project-7", 1}, {"empty", "project-6", 0},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				es, err := e.s.History(ctx, "", tc.room, "", 5)
				if err != nil || len(es) != tc.count {
					b.Fatal(es, err)
				}
			}
		})
	}
}

func BenchmarkSkippedAtDefaultLevel(b *testing.B) {
	e := newSurf(b)
	reader, writer := e.agent("reader"), e.agent("writer")
	for i := range 256 {
		e.send(SendInput{Agent: writer, Text: fmt.Sprint(i)})
	}
	b.ReportAllocs()
	for b.Loop() {
		es, err := e.s.Skipped(b.Context(), reader, LocalLabel, "", 10)
		if err != nil || len(es) != 0 {
			b.Fatal(len(es), err)
		}
	}
}

func TestSkippedAtDefaultLevelAvoidsStreamWalk(t *testing.T) {
	e := newSurf(t)
	reader, writer := e.agent("reader"), e.agent("writer")
	for i := range 32 {
		e.send(SendInput{Agent: writer, Text: fmt.Sprint(i)})
	}
	kept := 0
	keepHook = func() { kept++ }
	defer func() { keepHook = nil }()
	es, err := e.s.Skipped(t.Context(), reader, LocalLabel, "", 10)
	if err != nil || len(es) != 0 || kept != 0 {
		t.Fatalf("got %d entries, read %d records, err=%v", len(es), kept, err)
	}
}

func TestSkippedBudgetAcrossRoomsAfterLevelChange(t *testing.T) {
	e := newSurf(t)
	ctx := t.Context()
	team, err := e.s.CreateRoom(ctx, "team")
	if err != nil {
		t.Fatal(err)
	}
	reader, writer := e.agent("reader"), e.agent("writer")
	e.level(reader, "", store.LevelNone)
	var sent []string
	for i := range 24 {
		room := []string{LocalLabel, team.ID}[i%2]
		req := SendInput{Room: room, Agent: writer, Text: fmt.Sprintf("%d %s", i, strings.Repeat("x", 900)), To: []string{reader}}
		if i > 1 {
			req.ReplyTo = sent[i%2]
		}
		sent = append(sent, e.send(req).ID)
	}
	e.level(reader, "", store.LevelAll)
	e.restart()
	latest, err := e.s.Skipped(ctx, reader, "", "", 1)
	if err != nil || len(latest) != 1 || latest[0].ID != sent[23] {
		t.Fatal(ids(latest), err)
	}
	if _, err := e.s.Ack(ctx, reader, sent[23], ""); err != nil {
		t.Fatal(err)
	}
	e.send(SendInput{Agent: writer, Replaces: sent[22]})
	o := historyBudget(10)
	o.Skipped = true
	var got []string
	for len(got) < 22 {
		page, more, err := e.s.ViewPage(ctx, reader, o)
		if err != nil || len(page) == 0 {
			t.Fatal(ids(page), err)
		}
		full := o
		full.MinEntryBytes = nil
		want, partial, err := e.s.ViewPage(ctx, reader, full)
		if err != nil || more != partial || !reflect.DeepEqual(page, want) {
			t.Fatalf("before %q got %v more=%v, full %v more=%v err=%v", o.Before, ids(page), more, ids(want), partial, err)
		}
		got = append(ids(page), got...)
		o.Before = page[0].ID
	}
	if !slices.Equal(got, sent[:22]) {
		t.Fatalf("skipped %v want %v", got, sent[:22])
	}
}
