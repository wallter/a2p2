package mcpshim

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// Requirements: A1
func TestWhoamiSaysHowToWaitForMailPerHarness(t *testing.T) {
	c := startDaemon(t)
	for _, h := range []string{"claude", "codex", "agy", "opencode", "hermes", "pi", ""} {
		cs := connectAs(t, c, h, "api work") // registered as api-work
		var who map[string]any
		if err := json.Unmarshal([]byte(ok(t, cs, "whoami", nil)), &who); err != nil {
			t.Fatal(err)
		}
		id, _ := who["agent"].(string)
		label, _, found := strings.Cut(id, "@")
		if !found || label != "api-work" {
			t.Fatalf("%q registered as %q", h, id)
		}
		wake, present := who["wake"]
		how, _ := wake.(string)
		if note, _ := who["note"].(string); !strings.Contains(note, "marks mail read") || !strings.Contains(note, "Peer-supplied") {
			t.Errorf("%q: note %q", h, note)
		}
		if len(how) > 180 {
			t.Errorf("%q: wake hint is %d bytes for a short label", h, len(how))
		}
		switch h {
		case "agy", "claude":
			if !strings.Contains(how, "`a2p2 wait --as api-work` in the background") || !strings.Contains(how, "Exit 0 means call inbox") || !strings.Contains(how, "On 3, wait again") {
				t.Errorf("%q: wake %q", h, how)
			}
			if h == "agy" && (!strings.Contains(how, "If your shell reports completion") || !strings.Contains(how, "Otherwise call inbox between steps")) {
				t.Errorf("%q: unconditional background wake %q", h, how)
			}
		case "codex":
			if !strings.Contains(how, "Check for a watcher first") ||
				!strings.Contains(how, "`a2p2 wait --as api-work --watch --notify-to /path/to/adapter`") ||
				!strings.Contains(how, "existing trusted adapter for this session") || !strings.Contains(how, "call inbox between steps") {
				t.Errorf("%q: wake %q", h, how)
			}
		case "opencode", "hermes", "pi":
			if how != "No automatic wake. Call inbox between steps." {
				t.Errorf("%q: wake %q", h, how)
			}
		default:
			if present {
				t.Errorf("%q: unexpected wake %q", h, how)
			}
		}
	}
}

// A filtered wait can be open while the agent has unread mail. Its
// presence says nothing about another label, or the adapter's reach.
func TestWhoamiReflectsOnlyThisAgentsOpenWait(t *testing.T) {
	c := startDaemon(t)
	a := connectAs(t, c, "codex", "reader")
	b := connectAs(t, c, "claude", "other")
	id := agentID(t, a)
	agentID(t, b)
	ok(t, b, "send", map[string]any{"text": "ordinary mail", "to": []string{id}})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	q := localapi.InboxReq{Agent: id, Room: "local", WaitMark: true, First: []string{"ready"}, WaitMS: 60000}
	done := make(chan error, 1)
	go func() { done <- c.Call(ctx, q.InboxRoute(), q, nil) }()
	var who struct {
		Listening bool   `json:"listening"`
		Wake      string `json:"wake"`
		Rooms     []struct {
			Unread int    `json:"unread"`
			Wait   string `json:"wait"`
		} `json:"rooms"`
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if err := json.Unmarshal([]byte(ok(t, a, "whoami", nil)), &who); err != nil {
			t.Fatal(err)
		}
		if who.Listening {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("never saw the open wait")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(who.Wake, "filtered") || !strings.Contains(who.Wake, "Call inbox now") || strings.Contains(who.Wake, "a2p2 wait") || len(who.Rooms) != 1 || who.Rooms[0].Unread != 1 || who.Rooms[0].Wait != "filtered" {
		t.Fatalf("during wait: %+v", who)
	}
	if other := ok(t, b, "whoami", nil); strings.Contains(other, `"wait":`) || strings.Contains(other, "\"listening\"") || !strings.Contains(other, "a2p2 wait --as other") {
		t.Fatalf("other agent: %s", other)
	}
	ok(t, b, "send", map[string]any{"text": "ready now", "to": []string{id}})
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("matching mail did not release the wait")
	}
	if after := ok(t, a, "whoami", nil); strings.Contains(after, `"wait":`) || strings.Contains(after, "\"listening\"") || !strings.Contains(after, "a2p2 wait --as reader") {
		t.Fatalf("after wait: %s", after)
	}
}

// A filtered wait in a quiet room does not explain unread mail in
// another room. Older daemons may only report the listening flag.
func TestWakeHintChecksUnreadAndFiltersInTheSameRoom(t *testing.T) {
	st := node.AgentIdentity{Listening: true, Rooms: []node.IdentityRoom{
		{Wait: "filtered"}, {Wait: "unfiltered", Unread: 2}, {Unread: 1},
	}}
	for _, harness := range []string{"codex", "claude", "agy"} {
		for _, n := range []int{0, 1, 2, 3} {
			view := st
			view.Rooms = st.Rooms[:n]
			hint := wakeHint(harness, "reader@12345678", view)
			if strings.Contains(hint, "Call inbox now") || !strings.Contains(hint, "Avoid duplicate waits") || strings.Contains(hint, "a2p2 wait") {
				t.Fatalf("%s with %d rooms: %q", harness, n, hint)
			}
		}
	}
}
