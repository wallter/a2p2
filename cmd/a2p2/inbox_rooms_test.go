package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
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
		{"--max-bytes", "512", "--levels"},
		{"--max-bytes", "512", "--thread", "id", "--wait", "1"},
		{"--room", " "},
		{"--room", "local", "--all-rooms"},
		{"--all-rooms", "--thread", "id"},
		{"--room", "a", "--room", "b", "--level", "none"},
		{"--room", "a", "--room", "b", "--levels"},
		{"--room", "a", "--room", "b", "--thread", "id", "--wait", "1"},
		{"--level", "none"},
		{"--room", "local", "--all-rooms", "--level", "none"},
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

func TestWaitPrintAndSettleKeepSelectedRooms(t *testing.T) {
	f := &flakyDaemon{onSnapshot: func(path string, q localapi.InboxReq) {
		if path != localapi.Prefix+"inbox_wait" || !slices.Equal(q.Rooms, []string{"team", "local"}) {
			t.Errorf("snapshot on %s with rooms %v", path, q.Rooms)
		}
	}}
	f.version.Store("t")
	d := newDaemonForCLIWith(t, f.wrap)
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
	if f.peeks.Load() == 0 {
		t.Fatal("no snapshot during settle")
	}
}

func TestInboxRoomsRefuseReplacementDuringWait(t *testing.T) {
	var calls atomic.Int32
	f := &flakyDaemon{}
	f.version.Store("initial")
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return f.wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == localapi.Prefix+"inbox_wait" && calls.Add(1) == 1 {
				f.version.Store("replacement")
				http.Error(w, `{"error":"restart","code":"unavailable","retryable":true}`, http.StatusServiceUnavailable)
				return
			}
			h.ServeHTTP(w, r)
		}))
	})
	registerBob(t, d)
	d.mailBob(t, "alice", "pending")
	out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--room", "local", "--room", "team", "--wait", "121")
	if !errors.Is(err, errDaemonUpgraded) || out != "" || calls.Load() != 1 {
		t.Fatalf("calls %d, output %q, error %v", calls.Load(), out, err)
	}
}

func TestInboxMaxBytesReportsTruncatedText(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	id := d.mailBob(t, "alice", strings.Repeat("\x7f", 12000))
	out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--max-bytes", "32000")
	if err != nil || !strings.Contains(out, "bytes omitted") || !strings.Contains(out, "a2p2 inbox --thread "+id[:12]) {
		t.Fatalf("error %v, output tail %q", err, out[max(0, len(out)-250):])
	}
}

func TestWatchJSONUsesFullIDForCollisions(t *testing.T) {
	t.Parallel()
	id := strings.Repeat("ab", 32)
	for _, full := range []bool{false, true} {
		b := burst{newest: localapi.Entry{ID: id, IDsFull: full}}
		want := id[:12]
		if full {
			want = id
		}
		if got := b.watchLine("").ID; got != want {
			t.Fatalf("IDsFull %t: got %s, want %s", full, got, want)
		}
	}
}
