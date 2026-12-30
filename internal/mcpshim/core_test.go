package mcpshim

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func refusal(t *testing.T, cs *mcp.ClientSession, tool string, args map[string]any) localapi.Refusal {
	t.Helper()
	s, isErr := call(t, cs, tool, args)
	var m map[string]any
	var r localapi.Refusal
	if !isErr || json.Unmarshal([]byte(s), &m) != nil || len(m) != 3 || json.Unmarshal([]byte(s), &r) != nil || r.Error == "" {
		t.Fatalf("%s %v: want a refusal object, got %v %s", tool, args, isErr, s)
	}
	return r
}

func TestToolErrorsAreOneObjectWithACodeAndRetryable(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a, b := connect(t, c, "alice"), connect(t, c, "bob")
	bob := agentID(t, b)
	direct := idOf(t, ok(t, a, "send", map[string]any{"text": "for bob", "to": []string{bob}}))
	for _, x := range []struct {
		cs    *mcp.ClientSession
		tool  string
		args  map[string]any
		code  string
		retry bool
	}{
		{a, "send", map[string]any{"text": "x", "room": "nonexistent"}, node.ErrorNotFound, false},
		{a, "send", map[string]any{"text": " "}, node.ErrorInvalid, false},
		{a, "inbox", map[string]any{"wait_seconds": -1}, node.ErrorInvalid, false},
		{b, "ack", map[string]any{"id": direct}, node.ErrorNotShown, false},
		{a, "ack", map[string]any{"id": direct}, node.ErrorNotAllowed, false},
		{b, "ack", map[string]any{"id": strings.Repeat("0", 32)}, node.ErrorNotFound, false},
		{a, "send", map[string]any{"text": strings.Repeat("y", 20000)}, node.ErrorTooLarge, false},
	} {
		if r := refusal(t, x.cs, x.tool, x.args); r.Code != x.code || r.Retryable != x.retry {
			t.Errorf("%s %v: %+v, want %s retryable %v", x.tool, x.args, r, x.code, x.retry)
		}
	}
	dead := newShim(localapi.NewClient("/nonexistent.sock"), "h", "l", "").server("v")
	ct, st := mcp.NewInMemoryTransports()
	go dead.Run(context.Background(), st)
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "1"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	if r := refusal(t, cs, "inbox", nil); r.Code != node.ErrorUnavailable || !r.Retryable || !strings.Contains(r.Error, "unavailable") {
		t.Fatalf("dead daemon: %+v", r)
	}
}

func TestToolResultsDoNotEscapeHTML(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a, b := connect(t, c, "alice"), connectAll(t, c, "bob")
	agentID(t, a)
	agentID(t, b)
	text := `a < b && c > d </script>`
	ok(t, a, "send", map[string]any{"text": text})
	out := ok(t, b, "inbox", nil)
	if !strings.Contains(out, `"text":"`+text+`"`) || strings.Contains(out, `\`+"u00") {
		t.Fatalf("inbox = %s", out)
	}
	if es := parseEntries(t, out); len(es) != 1 || es[0].Text != text {
		t.Fatalf("entries = %+v", es)
	}
	if out := ok(t, b, "inbox", map[string]any{"recent": 1}); !strings.Contains(out, text) {
		t.Fatalf("recent = %s", out)
	}
}

func TestInboxWaitIsCappedSaysWhenItEndedEmptyAndACancelledWaitMarksNothing(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a, b := connect(t, c, "alice"), connectAll(t, c, "bob")
	agentID(t, a)
	agentID(t, b)
	res, err := b.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range res.Tools {
		if tl.Name == "inbox" && !strings.Contains(tl.Description, "wait_seconds max 30.") {
			t.Errorf("inbox description does not state the cap: %s", tl.Description)
		}
	}
	if _, isErr := call(t, b, "inbox", map[string]any{"wait_seconds": -1}); !isErr {
		t.Fatal("a negative wait was accepted")
	}
	start := time.Now()
	out := ok(t, b, "inbox", map[string]any{"wait_seconds": 1})
	var r struct {
		Waited   bool  `json:"waited"`
		Messages []any `json:"messages"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil || !r.Waited || r.Messages == nil || len(r.Messages) != 0 ||
		time.Since(start) < 900*time.Millisecond {
		t.Fatalf("empty wait = %s", out)
	}
	if out := ok(t, b, "inbox", nil); strings.Contains(out, "waited") {
		t.Fatalf("no wait asked, yet %s", out)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := b.CallTool(ctx, &mcp.CallToolParams{Name: "inbox", Arguments: map[string]any{"wait_seconds": 30}})
		done <- err
	}()
	time.Sleep(300 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the cancelled call did not end")
	}
	ok(t, a, "send", map[string]any{"text": "after the cancel"})
	time.Sleep(300 * time.Millisecond)
	if es := parseEntries(t, ok(t, b, "inbox", nil)); len(es) != 1 || es[0].Text != "after the cancel" {
		t.Fatalf("after a cancelled wait: %+v", es)
	}
}

func TestToolAnnotationsSayWhatEachToolChanges(t *testing.T) {
	t.Parallel()
	cs := connect(t, startDaemon(t), "a")
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	type hint struct{ readOnly, destructive, idempotent bool }
	want := map[string]hint{
		"whoami": {false, false, true}, "peers": {true, false, true},
		"inbox": {false, false, false}, "send": {false, true, false}, "reply": {false, false, false},
		"ask_human": {false, false, false}, "ack": {false, false, true},
	}
	for _, tl := range res.Tools {
		an := tl.Annotations
		if an == nil {
			t.Errorf("%s: no annotations", tl.Name)
			continue
		}
		w := want[tl.Name]
		if an.ReadOnlyHint != w.readOnly || an.IdempotentHint != w.idempotent {
			t.Errorf("%s: %+v, want %+v", tl.Name, an, w)
		}

		if !w.readOnly && (an.DestructiveHint == nil || *an.DestructiveHint != w.destructive) {
			t.Errorf("%s: destructiveHint %v, want %v", tl.Name, an.DestructiveHint, w.destructive)
		}
	}
}

func TestThreadReadAfterAMessageReturnsOnlyWhatFollows(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a, b := connect(t, c, "alice"), connectAll(t, c, "bob")
	agentID(t, a)
	agentID(t, b)
	root := idOf(t, ok(t, a, "send", map[string]any{"text": "root"}))
	r1 := idOf(t, ok(t, b, "reply", map[string]any{"id": root, "text": "one"}))
	other := idOf(t, ok(t, a, "send", map[string]any{"text": "elsewhere"}))
	all := parseEntries(t, ok(t, b, "inbox", map[string]any{"thread": root}))
	if len(all) != 2 {
		t.Fatalf("thread = %+v", all)
	}
	if es := parseEntries(t, ok(t, b, "inbox", map[string]any{"thread": root, "after": r1})); len(es) != 0 {
		t.Fatalf("after the last one: %+v", es)
	}
	idOf(t, ok(t, a, "reply", map[string]any{"id": r1, "text": "two"}))
	es := parseEntries(t, ok(t, b, "inbox", map[string]any{"thread": root, "after": r1}))
	if len(es) != 1 || es[0].Text != "two" {
		t.Fatalf("after one: %+v", es)
	}
	if es := parseEntries(t, ok(t, b, "inbox", map[string]any{"thread": root, "after": root})); len(es) != 2 || es[0].Text != "one" {
		t.Fatalf("after the root: %+v", es)
	}
	if r := refusal(t, b, "inbox", map[string]any{"thread": root, "after": other}); r.Code != node.ErrorNotFound {
		t.Fatalf("after outside the thread: %+v", r)
	}
	if r := refusal(t, b, "inbox", map[string]any{"after": r1}); r.Code != node.ErrorInvalid {
		t.Fatalf("after without thread: %+v", r)
	}

	if es := parseEntries(t, ok(t, b, "inbox", nil)); len(es) != 3 {
		t.Fatalf("unread after thread reads: %+v", es)
	}
}

func TestCreateRoomStartsEmptyAndAcceptsAnAddressedBriefByID(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	lead, reviewer := connect(t, c, "lead"), connect(t, c, "reviewer")
	to := agentID(t, reviewer)
	args := map[string]any{"label": "review"}
	room := parse(t, ok(t, lead, "create_room", args))
	if !core.ValidRoom(room.Room) || room.RoomLabel != "review" {
		t.Fatalf("created room = %+v", room)
	}
	if r := refusal(t, lead, "create_room", args); r.Code != node.ErrorAlreadyDone {
		t.Fatalf("duplicate label = %+v", r)
	}
	for _, label := range []string{"", "local", "two words"} {
		if r := refusal(t, lead, "create_room", map[string]any{"label": label}); r.Code != node.ErrorInvalid {
			t.Errorf("label %q = %+v", label, r)
		}
	}
	for _, id := range []string{"local", room.Room} {
		if s := ok(t, lead, "inbox", map[string]any{"room": id, "recent": 5}); !isEmpty(t, s) {
			t.Fatalf("creation posted in %s: %s", id, s)
		}
	}
	brief := ok(t, lead, "send", map[string]any{"room": room.Room, "to": []string{to}, "text": "Review the patch"})
	mail := parseEntries(t, ok(t, reviewer, "inbox", map[string]any{"room": room.Room}))
	if len(mail) != 1 || mail[0].ID != idOf(t, brief) || mail[0].RoomLabel != room.RoomLabel {
		t.Fatalf("reviewer's inbox = %+v", mail)
	}
}
