package main

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func TestInboxRoomFlagsAndByteBounds(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"--max-bytes", "-1"},
		{"--max-bytes", "511"},
		{"--max-bytes", "32001"},
		{"--thread", "id", "--limit", "1"},
		{"--room", " "},
		{"--room", "a", "--room", "b", "--thread", "id"},
	} {
		if err := inbox(newCmd(t.Context(), "inbox"), args); !errors.Is(err, errUsage) {
			t.Errorf("%v: %v", args, err)
		}
	}
	for _, name := range []string{"inbox", "wait"} {
		c := newCmd(t.Context(), name)
		rooms := c.inboxRooms()
		if err := c.fs.Parse([]string{"--room", "a", "--room", "a"}); err != nil {
			t.Fatal(err)
		}
		if room, names := rooms.scope(); room != "a" || names != nil {
			t.Fatalf("%q %v", room, names)
		}
		if err := c.fs.Parse([]string{"--room", "b"}); err != nil {
			t.Fatal(err)
		}
		if room, names := rooms.scope(); room != "" || !slices.Equal(names, []string{"a", "b"}) {
			t.Fatalf("%q %v", room, names)
		}
	}
}

func TestInboxMaxBytesPagesSelectedRooms(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	registerBob(t, d)
	alice, err := d.s.Register(t.Context(), "test", "alice", "/w/alice")
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat("x", 1200)
	older, err := d.s.Send(t.Context(), node.SendInput{Agent: alice.ID, Room: "team", Text: body, To: []string{"bob"}})
	if err != nil {
		t.Fatal(err)
	}
	newer := d.mailBob(t, "alice", body)
	read := func(budget string, extra ...string) localapi.InboxResp {
		t.Helper()
		args := []string{"--as", "bob", "--room", "local", "--room", "team", "--max-bytes", budget, "--json"}
		out, _, err := d.run(t, false, "", "inbox", append(args, extra...)...)
		var page localapi.InboxResp
		if err != nil || json.Unmarshal([]byte(out), &page) != nil {
			t.Fatalf("budget %s: %s %v", budget, out, err)
		}
		return page
	}
	for _, budget := range []string{"0", "32000"} {
		if page := read(budget, "--peek"); len(page.Entries) != 2 || page.More != 0 {
			t.Fatalf("%s: %+v", budget, page)
		}
	}
	if page := read("2000"); len(page.Entries) != 1 || page.Entries[0].ID != older.ID || page.More != 1 {
		t.Fatalf("first page: %+v", page)
	}
	if page := read("0"); len(page.Entries) != 1 || page.Entries[0].ID != newer || page.More != 0 {
		t.Fatalf("remaining unread: %+v", page)
	}
}

func TestInboxMaxBytesReportsTruncatedText(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	registerBob(t, d)
	id := d.mailBob(t, "alice", strings.Repeat("\x7f", 12000))
	out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--max-bytes", "32000")
	if err != nil || !strings.Contains(out, "bytes left out") || !strings.Contains(out, "a2p2 inbox --thread "+id[:12]) {
		t.Fatalf("error %v, output tail %q", err, out[max(0, len(out)-250):])
	}
}
