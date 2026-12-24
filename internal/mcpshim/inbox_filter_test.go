package mcpshim

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func TestInboxFiltersPageAndConfirmOnlyMatches(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connectAll(t, c, "lead")
	a1 := agentID(t, a)
	b, d := newWriter(t, c, "bob"), newWriter(t, c, "dev")
	wrongSender := d.send(localapi.SendReq{Text: "DONE: other task", To: []string{a1}})
	wrongWord := b.send(localapi.SendReq{Text: "done: lowercase"})
	one := b.send(localapi.SendReq{Text: "DONE: first"})
	two := b.send(localapi.SendReq{Text: "BLOCKED second"})
	read := func(seen string) heldPage {
		t.Helper()
		args := map[string]any{"room": "local", "from": []string{b.id, "other"}, "first": []string{"DONE", "BLOCKED:"}, "limit": 1, "max_bytes": 1024, "seen": seen}
		text := ok(t, a, "inbox", args)
		var p heldPage
		if len(text) > 1024 || json.Unmarshal([]byte(text), &p) != nil {
			t.Fatal(text)
		}
		return p
	}
	first := read("")
	if !slices.Equal(ids(first), []string{one}) || first.More != 1 || first.Seen == "" {
		t.Fatal(first)
	}
	if r := refusal(t, a, "ack", map[string]any{"id": wrongSender}); r.Code != node.ErrorNotShown {
		t.Fatal(r)
	}
	second := read(first.Seen)
	if !slices.Equal(ids(second), []string{two}) || second.More != 0 || second.Seen == "" || second.Confirmed != 1 {
		t.Fatal(second)
	}
	empty := read(second.Seen)
	if empty.Confirmed != 1 || empty.More != 0 || empty.Seen != "" || len(empty.Messages) != 0 {
		t.Fatal(empty)
	}
	rest, _ := readHeld(t, a, "")
	if !slices.Equal(ids(rest), []string{wrongSender, wrongWord}) {
		t.Fatal(rest)
	}
}

func TestInvalidInboxFiltersKeepSeenToken(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connectAll(t, c, "lead")
	agentID(t, a)
	b := newWriter(t, c, "bob")
	id := b.send(localapi.SendReq{Text: "hello"})
	p, _ := readHeld(t, a, "")
	for _, args := range []map[string]any{
		{"from": []string{}}, {"first": []string{}}, {"from": []string{""}}, {"from": []string{"bob@x"}},
		{"first": []string{strings.Repeat("a", node.MaxInboxFilterBytes+1)}},
		{"from": slices.Repeat([]string{"bob"}, node.MaxInboxFilters+1)},
		{"first": []string{"hello"}, "peek": true}, {"first": []string{"hello"}, "recent": 1},
		{"from": []string{"bob"}, "skipped": true}, {"from": []string{"bob"}, "thread": id},
		{"first": []string{"hello"}, "fetch": strings.Repeat("a", 96)},
	} {
		args["seen"] = p.Seen
		if r := refusal(t, a, "inbox", args); r.Code != node.ErrorInvalid {
			t.Fatalf("%v: %+v", args, r)
		}
	}
	if got, _ := readHeld(t, a, p.Seen); got.Confirmed != 1 {
		t.Fatal(got)
	}
}

func TestOlderDaemonCannotIgnoreInboxFilters(t *testing.T) {
	t.Parallel()
	_, home := startDaemonHome(t)
	c := proxy(t, daemon.SockPath(home), func(path string, body []byte) []byte {
		if path == "/v2/inbox" {
			t.Error("retried unfiltered")
		}
		return body
	}, func(path string, status int, body []byte) (int, []byte) {
		if path == "/v2/inbox_wait" {
			return 404, []byte(`{"error":"no such local API call","code":"invalid_request"}`)
		}
		return status, body
	})
	a := connect(t, c, "lead")
	for _, k := range []string{"from", "first"} {
		if r := refusal(t, a, "inbox", map[string]any{k: []string{"bob"}}); r.Code != node.ErrorVersion || !strings.Contains(r.Error, "a2p2 stop") {
			t.Fatal(r)
		}
	}
}

func TestFilteredInboxWaitLeavesOtherMailUnread(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connectAll(t, c, "lead")
	agentID(t, a)
	b := newWriter(t, c, "bob")
	id := b.send(localapi.SendReq{Text: "NOTE: progress"})
	text := ok(t, a, "inbox", map[string]any{"first": []string{"DONE"}, "wait_seconds": 1, "seen": ""})
	var p struct {
		Waited bool `json:"waited"`
		heldPage
	}
	if json.Unmarshal([]byte(text), &p) != nil || !p.Waited || len(p.Messages) != 0 || p.Seen != "" || p.More != 0 {
		t.Fatal(text)
	}
	if rest, _ := readHeld(t, a, ""); !slices.Equal(ids(rest), []string{id}) {
		t.Fatal(rest)
	}
}
