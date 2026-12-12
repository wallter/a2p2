package mcpshim

// D95: relay labels as an agent sees them. An MCP server never registers
// with harness relay, and the answer a reserved relay sends reaches the
// asking agent with person "yours, relayed by <label>" in inbox, its
// thread and peek.

import (
	"context"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
)

// TestAnMCPServerRefusesTheRelayHarness: a2p2 mcp --harness relay, in any
// case, refuses every tool call and Run refuses to start, even for a
// reserved label.
func TestAnMCPServerRefusesTheRelayHarness(t *testing.T) {
	c := startDaemon(t)
	ctx := context.Background()
	if err := c.Call(ctx, "relay_add", localapi.RelayReq{Label: "slack"}, nil); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"relay", "Relay"} {
		cs := connectAs(t, c, h, "slack")
		if s, isErr := call(t, cs, "whoami", nil); !isErr || !strings.Contains(s, "harness name relay is reserved") {
			t.Errorf("harness %q: whoami %v %s", h, isErr, s)
		}
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		if err := Run(cctx, c, h, "slack", "/w", "", "v0"); err == nil || !strings.Contains(err.Error(), "harness name relay is reserved") {
			t.Errorf("harness %q: Run: %v", h, err)
		}
	}
	// And an agent harness cannot take the reserved label.
	cs := connectAs(t, c, "claude", "slack")
	if s, isErr := call(t, cs, "whoami", nil); !isErr || !strings.Contains(s, "reserved as the person's relay") {
		t.Errorf("claude as slack: whoami %v %s", isErr, s)
	}
}

// TestAnAgentReadsARelayedAnswerAsThePersonsRelayed: the relay's reply
// to ask_human reads person "yours, relayed by slack" in inbox, peek and
// the thread; the person's own answer still reads yours.
func TestAnAgentReadsARelayedAnswerAsThePersonsRelayed(t *testing.T) {
	c := startDaemon(t)
	ctx := context.Background()
	if err := c.Call(ctx, "relay_add", localapi.RelayReq{Label: "slack"}, nil); err != nil {
		t.Fatal(err)
	}
	var r localapi.Status
	if err := c.Call(ctx, "status", nil, &r); err != nil {
		t.Fatal(err)
	}
	has := false
	for _, f := range r.Features {
		has = has || f == localapi.FeatureRelayLabel
	}
	if !has {
		t.Fatalf("status features %v lack %s", r.Features, localapi.FeatureRelayLabel)
	}
	var relay struct {
		ID string `json:"id"`
	}
	if err := c.Call(ctx, "register", localapi.RegisterReq{Harness: "relay", Label: "slack"}, &relay); err != nil {
		t.Fatal(err)
	}
	a := connect(t, c, "alice")
	agentID(t, a)
	q := idOf(t, ok(t, a, "ask_human", map[string]any{"question": "deploy?"}))
	if err := c.Call(ctx, "send", localapi.SendReq{Agent: relay.ID, Text: "[via slack] yes", ReplyTo: q}, nil); err != nil {
		t.Fatal(err)
	}
	want := `"person":"yours, relayed by slack"`
	for what, s := range map[string]string{
		"peek":   ok(t, a, "inbox", map[string]any{"peek": true}),
		"thread": ok(t, a, "inbox", map[string]any{"thread": q}),
		"inbox":  ok(t, a, "inbox", nil),
	} {
		if !strings.Contains(s, want) || strings.Contains(s, `"person":"`+personYours+`"`) {
			t.Errorf("%s: %s", what, s)
		}
	}
}
