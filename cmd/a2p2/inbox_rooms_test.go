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
	for _, args := range [][]string{
		{"--max-bytes", "-1"},
		{"--max-bytes", "511"},
		{"--max-bytes", "32001"},
		{"--max-bytes", "512", "--levels"},
		{"--max-bytes", "512", "--thread", "id"},
		{"--room", " "},
		{"--room", "a", "--room", "b", "--level", "none"},
		{"--room", "a", "--room", "b", "--levels"},
		{"--room", "a", "--room", "b", "--thread", "id", "--wait", "1"},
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
	d := newDaemonForCLI(t)
	registerBob(t, d)
	for range 2 {
		d.mailBob(t, "alice", strings.Repeat("x", 1200))
	}
	for _, budget := range []string{"2000", "0", "32000"} {
		out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--room", "team", "--room", "local", "--max-bytes", budget, "--peek", "--json")
		var page localapi.InboxResp
		want := 2
		if budget == "2000" {
			want = 1
		}
		if err != nil || json.Unmarshal([]byte(out), &page) != nil || len(page.Entries) != want || page.More != 2-want {
			t.Fatalf("budget %s: %s %v", budget, out, err)
		}
	}
}

func TestWaitPrintAndSettleKeepSelectedRooms(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	if _, err := d.s.CreateRoom(t.Context(), "outside"); err != nil {
		t.Fatal(err)
	}
	d.mailBob(t, "alice", "one")
	alice, err := d.s.Register(t.Context(), "test", "alice", "/w/alice")
	if err != nil {
		t.Fatal(err)
	}
	for _, room := range []string{"team", "outside"} {
		if _, err := d.s.Send(t.Context(), node.SendInput{Agent: alice.ID, Room: room, Text: room, To: []string{"bob"}}); err != nil {
			t.Fatal(err)
		}
	}
	out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--room", "team", "--room", "local", "--wait", "5", "--settle", "1", "--print", "--json")
	var page localapi.InboxResp
	if err != nil || json.Unmarshal([]byte(out), &page) != nil || len(page.Entries) != 2 || strings.Contains(out, "outside") {
		t.Fatalf("%s %v", out, err)
	}
}
