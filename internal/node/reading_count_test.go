package node

import (
	"fmt"
	"slices"
	"strings"
	"testing"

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
