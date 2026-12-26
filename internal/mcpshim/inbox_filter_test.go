package mcpshim

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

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
	read := func() heldPage {
		t.Helper()
		args := map[string]any{"room": "local", "from": []string{b.id, "other"}}
		var p heldPage
		if text := ok(t, a, "inbox", args); json.Unmarshal([]byte(text), &p) != nil {
			t.Fatal(text)
		}
		return p
	}
	if p := read(); !slices.Equal(ids(p), []string{wrongWord, one, two}) || p.More != 0 {
		t.Fatal(p)
	}
	if r := refusal(t, a, "ack", map[string]any{"id": wrongSender}); r.Code != node.ErrorNotShown {
		t.Fatal(r)
	}
	empty := read()
	if empty.More != 0 || len(empty.Messages) != 0 {
		t.Fatal(empty)
	}
	rest, _ := readHeld(t, a)
	if !slices.Equal(ids(rest), []string{wrongSender}) {
		t.Fatal(rest)
	}
}

func TestInvalidInboxFiltersMarkNothingSeen(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connectAll(t, c, "lead")
	agentID(t, a)
	b := newWriter(t, c, "bob")
	id := b.send(localapi.SendReq{Text: "hello"})
	for _, args := range []map[string]any{
		{"from": []string{}}, {"from": []string{""}}, {"from": []string{"bob@x"}},
		{"from": slices.Repeat([]string{"bob"}, node.MaxInboxFilters+1)},
		{"from": []string{"bob"}, "skipped": true}, {"from": []string{"bob"}, "thread": id},
		{"from": []string{"bob"}, "peek": true}, {"from": []string{"bob"}, "recent": 1},
		{"from": []string{"bob"}, "fetch": strings.Repeat("a", 96)},
	} {
		if r := refusal(t, a, "inbox", args); r.Code != node.ErrorInvalid {
			t.Fatalf("%v: %+v", args, r)
		}
	}
	if got, _ := readHeld(t, a); len(got.Messages) != 1 {
		t.Fatal(got)
	}
}

func TestFilteredInboxWaitLeavesOtherMailUnread(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connectAll(t, c, "lead")
	agentID(t, a)
	b := newWriter(t, c, "bob")
	id := b.send(localapi.SendReq{Text: "NOTE: progress"})
	text := ok(t, a, "inbox", map[string]any{"from": []string{"nobody"}, "wait_seconds": 1})
	var p struct {
		Waited bool `json:"waited"`
		heldPage
	}
	if json.Unmarshal([]byte(text), &p) != nil || !p.Waited || len(p.Messages) != 0 || p.More != 0 {
		t.Fatal(text)
	}
	if rest, _ := readHeld(t, a); !slices.Equal(ids(rest), []string{id}) {
		t.Fatal(rest)
	}
}
