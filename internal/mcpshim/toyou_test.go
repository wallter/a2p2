package mcpshim

import (
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func TestWhoamiPeekAndAPageSplitTheCountOnlyWhenMailNamesTheAgent(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	bob := newWriter(t, c, "bob")
	a := connectAll(t, c, "alice")
	me := agentID(t, a)
	bob.send(localapi.SendReq{Text: "to the room"})
	peek := map[string]any{"peek": true}
	for _, s := range []string{ok(t, a, "whoami", nil), ok(t, a, "inbox", peek)} {
		if !strings.Contains(s, `"unread":1`) || strings.Contains(s, "to_you") {
			t.Fatal(s)
		}
	}
	for range 3 {
		bob.send(localapi.SendReq{Text: strings.Repeat("for you ", 60), To: []string{me}})
	}
	for _, s := range []string{ok(t, a, "whoami", nil), ok(t, a, "inbox", peek)} {
		if !strings.Contains(s, `"unread":4,"to_you":3`) {
			t.Fatal(s)
		}
	}
	if s := ok(t, a, "inbox", map[string]any{"limit": 2}); !strings.Contains(s, `"more":2,"more_to_you":2`) {
		t.Fatal(s)
	}
	// The added count keeps a page within its budget.
	for budget := node.MinInboxBytes * 2; budget < 2400; budget += 7 {
		if s := ok(t, a, "inbox", map[string]any{"max_bytes": budget}); len(s) > budget {
			t.Fatalf("%d bytes over a budget of %d", len(s), budget)
		}
	}
}

func TestWhoamiShowsNoUnreadCountForARoomAtLevelNone(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	bob := newWriter(t, c, "bob")
	a := connect(t, c, "alice")
	me := agentID(t, a)
	ok(t, a, "inbox", map[string]any{"level": "none", "peek": true})
	bob.send(localapi.SendReq{Text: "for you", To: []string{me}})
	if s := ok(t, a, "whoami", nil); !strings.Contains(s, `"level":"none"}`) || strings.Contains(s, `"unread"`) {
		t.Fatal(s)
	}
}
