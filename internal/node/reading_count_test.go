package node

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// A busy thread with a long first line shared by every reply.
func BenchmarkUnreadThread(b *testing.B) {
	e := newSurf(b)
	reader, a := e.agent("reader"), e.agent("alice")
	to := []string{reader}
	root := e.send(SendInput{Agent: a, Text: strings.Repeat("one two ", 1024), To: to})
	for range 255 {
		e.send(SendInput{Agent: a, ReplyTo: root.ID, Text: strings.Repeat("x", 1024), To: to})
	}
	ctx, room := b.Context(), e.s.LocalRoom()
	b.Run("hooks", func(b *testing.B) {
		for b.Loop() {
			u, err := e.s.Unread(ctx, reader, "", true)
			if err != nil || u.Count != 256 || len(u.From) != 1 || len(u.First) != maxFirstLines {
				b.Fatalf("%+v: %v", u, err)
			}
		}
	})
	b.Run("identity", func(b *testing.B) {
		for b.Loop() {
			who, err := e.s.Identity(ctx, reader)
			if err != nil || len(who.Rooms) != 1 || who.Rooms[0].Unread != 256 {
				b.Fatalf("%+v: %v", who, err)
			}
		}
	})
	for _, tc := range []struct {
		name string
		opts InboxOpts
		want int
	}{
		{"wake", InboxOpts{Mark: true}, 256},
		{"signal", InboxOpts{Mark: true, SignalOnly: true}, 256},
		{"filtered", InboxOpts{Mark: true, First: []string{"READY"}}, 0},
		{"rearmed", InboxOpts{Mark: true}, 0},
	} {
		b.Run(tc.name, func(b *testing.B) {
			e.s.reported = reportedMarks{}
			if tc.name == "rearmed" {
				v, err := e.s.Inbox(ctx, reader, room, tc.opts)
				if err != nil || v.Unread != 256 {
					b.Fatalf("preparing wait: %d unread: %v", v.Unread, err)
				}
				if ok, err := e.s.CommitMark(reader, v.Mark); err != nil || !ok {
					b.Fatalf("commit confirmed=%v: %v", ok, err)
				}
			}
			for b.Loop() {
				v, err := e.s.Inbox(ctx, reader, room, tc.opts)
				if err != nil || v.Unread != tc.want {
					b.Fatalf("%d unread: %v", v.Unread, err)
				}
			}
		})
	}
	b.Run("inbox", func(b *testing.B) {
		for b.Loop() {
			view, err := e.s.m.Inbox(ctx, room, "reader")
			if err != nil || len(view.Entries) != 256 {
				b.Fatalf("%d: %v", len(view.Entries), err)
			}
		}
	})
	// No receipt, so the same backlog is measured on every iteration.
	b.Run("seen", func(b *testing.B) {
		reads := []store.Read{{Key: root.ID, Version: root.ID}}
		for b.Loop() {
			rs, err := e.s.m.Seen(ctx, room, "reader", reads)
			if err != nil || len(rs) != 1 || rs[0].Reason != SeenNotShown {
				b.Fatalf("%+v: %v", rs, err)
			}
		}
	})
}

func TestUnreadCountTracksEditsAndConfirmations(t *testing.T) {
	e := newSurf(t)
	a, b := e.agent("alice"), e.agent("bob")
	ctx := t.Context()
	check := func(want int) {
		t.Helper()
		who, err := e.s.Identity(ctx, b)
		if err != nil || len(who.Rooms) != 1 || who.Rooms[0].Unread != want {
			t.Fatalf("want %d unread, got %+v: %v", want, who, err)
		}
		v, err := e.s.m.Inbox(ctx, e.s.LocalRoom(), "bob")
		if err != nil || len(v.Entries) != want || v.levels[e.s.LocalRoom()] != who.Rooms[0].Level {
			t.Fatalf("inbox %+v: %v", v, err)
		}
	}
	root := e.send(SendInput{Agent: a, Text: "draft", To: []string{b}})
	check(1)
	read := []store.Read{{Key: root.ID, Version: root.ID}}
	confirm := func(reason string) {
		t.Helper()
		rs, err := e.s.Seen(ctx, b, read)
		if err != nil || len(rs) != 1 || rs[0].Confirmed || rs[0].Reason != reason {
			t.Fatalf("want %s, got %+v: %v", reason, rs, err)
		}
	}
	confirm(SeenNotShown)
	e.inbox(b)
	e.send(SendInput{Agent: a, Text: "revision", Replaces: root.ID})
	check(1)
	confirm(SeenVersionChanged)
	e.read(b)
	check(0)
	e.send(SendInput{Agent: a, Text: "final", Replaces: root.ID})
	check(1)
	e.read(b)
	e.send(SendInput{Agent: a, Replaces: root.ID})
	check(1)
	e.read(b)
	check(0)
}

func TestParentPreviewBoundaries(t *testing.T) {
	full := strings.Repeat("界", parentLineRunes)
	for input, want := range map[string]string{
		"\n \t\r\n first\u2003second\nthird": "first second",
		"1 2 3 4 5 6 7 8   \n9":              "1 2 3 4 5 6 7 8",
		"1 2 3 4 5 6 7 8 9":                  "1 2 3 4 5 6 7 8...",
		full + "  \nmore":                    full,
		full + "  more":                      full + "...",
		full + "界":                           full + "...",
	} {
		if got := startWords(input); got != want {
			t.Errorf("startWords(%q)=%q, want %q", input, got, want)
		}
	}
}

func TestUnreadIncludesWritersBeyondPreviewLimit(t *testing.T) {
	e := newSurf(t)
	reader, a, b := e.agent("reader"), e.agent("alice"), e.agent("bob")
	to := []string{reader}
	full := strings.Repeat("界", firstLineRunes)
	root := e.send(SendInput{Agent: a, To: to, Text: full + "\nsecond line"})
	for range maxFirstLines - 1 {
		e.send(SendInput{Agent: a, To: to, Text: full + "x", ReplyTo: root.ID})
	}
	e.send(SendInput{Agent: b, To: to, Text: "later"})
	for _, lines := range []bool{false, true} {
		u, err := e.s.Unread(t.Context(), reader, "", lines)
		if err != nil || u.Count != maxFirstLines+1 || !slices.Equal(u.From, []string{a, b}) || !slices.Equal(u.FromHere, u.From) {
			t.Fatalf("%+v: %v", u, err)
		}
		if !lines {
			if len(u.First) != 0 {
				t.Fatal("unexpected preview")
			}
			continue
		}
		if len(u.First) != maxFirstLines || u.First[0].Line != full || u.First[1].Line != full+"..." {
			t.Fatalf("previews %+v", u.First)
		}
	}
	if got := len(e.read(reader)); got != maxFirstLines+1 {
		t.Fatalf("after summaries got %d entries", got)
	}
}

// Compare the streaming selection against a round-by-round read including
// uneven backlogs, empty rooms and more rooms than available lines.
func TestPeekRoundsFollowUnreadRoomOrder(t *testing.T) {
	for _, sizes := range [][]int{{}, {0}, {1, 0, 3, 12, 5}, {20, 20, 20}, {3, 1, 0, 2, 1, 5, 1, 1, 1, 1, 1, 2}} {
		var p previewLines
		for room, size := range sizes {
			for round := range size {
				p.add(Entry{ID: fmt.Sprintf("%d/%d", room, round)}, round)
			}
		}
		var want, got []string
		for round := range maxFirstLines {
			for room, size := range sizes {
				if round < size && len(want) < maxFirstLines {
					want = append(want, fmt.Sprintf("%d/%d", room, round))
				}
			}
		}
		for _, e := range p.entries {
			got = append(got, e.ID)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%v: got %v, want %v", sizes, got, want)
		}
	}
}

func TestCaughtUpInboxSkipsStreamHeadsUntilAnEdit(t *testing.T) {
	e := newSurf(t)
	reader, writer := e.agent("reader"), e.agent("alice")
	msg := e.send(SendInput{Agent: writer, Text: "draft"})
	seedOtherStreams(t, e, 8)
	if got := e.read(reader); len(got) != 9 {
		t.Fatal(len(got))
	}
	ctx := t.Context()
	kept := 0
	keepHook = func() { kept++ }
	defer func() { keepHook = nil }()
	who, err := e.s.Identity(ctx, reader)
	if err != nil || len(who.Rooms) != 1 || who.Rooms[0].Unread != 0 || who.Rooms[0].Level != store.LevelAll {
		t.Fatal(who, err)
	}
	u, err := e.s.Unread(ctx, reader, "", true)
	if err != nil || u.Count != 0 || len(u.First) != 0 {
		t.Fatal(u, err)
	}
	if got := e.inbox(reader); len(got) != 0 || kept != 0 {
		t.Fatalf("caught up: %d entries, %d records decoded", len(got), kept)
	}
	keepHook = nil
	e.send(SendInput{Agent: writer, Replaces: msg.ID, Text: "final"})
	who, err = e.s.Identity(ctx, reader)
	if err != nil || who.Rooms[0].Unread != 1 {
		t.Fatal(who, err)
	}
	if got := e.read(reader); len(got) != 1 || got[0].Kind != EntryReplaced || got[0].Text != "final" {
		t.Fatal(got)
	}
}

// Only an exhausted, unchanged subscription can skip room metadata.
func TestInboxDefersMetadataUntilNeeded(t *testing.T) {
	e := newSurf(t)
	const label = "reader"
	reader, writer := e.agent(label), e.agent("writer")
	check := func(level string, want bool) {
		t.Helper()
		loaded := false
		err := e.s.m.readView(t.Context(), e.s.LocalRoom(), func(v *roomView) error {
			_, err := v.inboxAgent(label, level, func(v *roomView) error {
				loaded = true
				return v.loadForEntries()
			})
			return err
		})
		if err != nil || loaded != want {
			t.Fatalf("level %q: loaded metadata = %v, want %v, err = %v", level, loaded, want, err)
		}
	}
	check("", false)
	check(store.LevelAddressed, true)
	e.send(SendInput{Agent: writer, Text: "ready"})
	check("", true)
	if got := e.read(reader); len(got) != 1 {
		t.Fatal(got)
	}
	check("", false)
}

func TestCaughtUpInboxStillReportsGap(t *testing.T) {
	e := newSurf(t)
	ctx, room := t.Context(), e.s.LocalRoom()
	reader := e.agent("reader")
	seedOtherStreams(t, e, 1)
	if got := e.read(reader); len(got) != 1 {
		t.Fatal(got)
	}
	_, err := e.st.Exchange(ctx, room, 0, func(tx *store.Tx) error {
		return tx.NoteKnown(room, "peer", e.s.m.ID, map[string]int64{"0000000000000001": 2}, time.Now())
	})
	if err != nil {
		t.Fatal(err)
	}
	v, err := e.s.m.Inbox(ctx, room, "reader")
	if err != nil || len(v.Entries) != 0 || len(v.Waiting) != 1 || v.Waiting[0].Reason != WaitGap ||
		v.Waiting[0].Have != 1 || v.Waiting[0].Known != 2 {
		t.Fatalf("expected a gap after the confirmed position: %+v, %v", v, err)
	}
}

// Measure a session start, a hook and a watcher rearming across quiet rooms.
func BenchmarkIdleRooms(b *testing.B) {
	e := newSurf(b)
	reader := e.agent("reader")
	for i := 1; i < 16; i++ {
		if _, err := e.s.CreateRoom(b.Context(), fmt.Sprintf("idle%d", i)); err != nil {
			b.Fatal(err)
		}
	}
	b.Run("identity", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			v, err := e.s.Identity(b.Context(), reader)
			if err != nil || len(v.Rooms) != 16 {
				b.Fatal(v, err)
			}
		}
	})
	b.Run("unread", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			v, err := e.s.Unread(b.Context(), reader, "", true)
			if err != nil || v.Count != 0 {
				b.Fatal(v, err)
			}
		}
	})
	b.Run("wait", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			v, err := e.s.Inbox(b.Context(), reader, "", InboxOpts{Mark: true, SignalOnly: true})
			if err != nil || v.Unread != 0 {
				b.Fatal(v, err)
			}
		}
	})
}

func BenchmarkCaughtUpInbox(b *testing.B) {
	for _, streams := range []int{0, 1, 128} {
		e := newSurf(b)
		reader := e.agent("reader")
		seedOtherStreams(b, e, streams)
		for n := 0; n < streams; {
			es := e.read(reader)
			if len(es) == 0 {
				b.Fatalf("confirmed %d of %d", n, streams)
			}
			n += len(es)
		}
		b.Run(fmt.Sprintf("identity-%d", streams), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				who, err := e.s.Identity(b.Context(), reader)
				if err != nil || who.Rooms[0].Unread != 0 {
					b.Fatal(who, err)
				}
			}
		})
		b.Run(fmt.Sprintf("inbox-%d", streams), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				v, err := e.s.m.Inbox(b.Context(), e.s.LocalRoom(), "reader")
				if err != nil || len(v.Entries) != 0 {
					b.Fatal(v, err)
				}
			}
		})
	}
}

// BenchmarkOnePending measures the fallback when a new message arrives.
func BenchmarkOnePending(b *testing.B) {
	e := newSurf(b)
	reader := e.agent("reader")
	e.send(SendInput{Agent: e.agent("writer"), Text: "review"})
	b.ReportAllocs()
	for b.Loop() {
		who, err := e.s.Identity(b.Context(), reader)
		if err != nil || who.Rooms[0].Unread != 1 {
			b.Fatal(who, err)
		}
	}
}

// A pending file request must not count as a decision for its sender.
func BenchmarkPendingRequest(b *testing.B) {
	e := newSurf(b)
	reader := e.agent("reader")
	q := store.Request{Room: e.s.LocalRoom(), Created: time.Now(), Kind: store.RequestSendFiles, ID: "a", Draft: `{"agent":"reader","text":"review"}`}
	if err := e.st.CreateRequest(b.Context(), q); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		who, err := e.s.Identity(b.Context(), reader)
		if err != nil || who.Rooms[0].Unread != 0 {
			b.Fatal(who, err)
		}
	}
}
