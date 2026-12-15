package node

import (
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
	b.Run("identity", func(b *testing.B) {
		for b.Loop() {
			who, err := e.s.Identity(ctx, reader)
			if err != nil || len(who.Rooms) != 1 || who.Rooms[0].Unread != 256 {
				b.Fatalf("%+v: %v", who, err)
			}
		}
	})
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
