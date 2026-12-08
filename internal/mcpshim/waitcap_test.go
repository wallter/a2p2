package mcpshim

import (
	"context"
	"strings"
	"testing"
)

// F6: the wait cap is per harness. Claude Code takes the daemon's limit
// (120 s) unless MCP_TOOL_TIMEOUT is set lower; Codex and every harness
// whose tool timeout is not cited keep 30 s.
func TestInboxWaitCapIsPerHarness(t *testing.T) {
	env := func(v string) func(string) string { return func(string) string { return v } }
	for _, tc := range []struct {
		harness, timeout string
		want             int
	}{
		{"claude", "", 120},
		{"claude", "600000", 120},
		{"claude", "70000", 60},
		{"claude", "20000", 10},
		{"claude", "5000", 0},
		{"claude", "junk", 30},
		{"codex", "", 30},
		{"agy", "", 30},
		{"mystery", "", 30},
		{"test", "", 30},
	} {
		if got := waitCap(tc.harness, env(tc.timeout)); got != tc.want {
			t.Errorf("waitCap(%s, %q) = %d, want %d", tc.harness, tc.timeout, got, tc.want)
		}
	}
}

func TestInboxToolDescriptionAndRefusalStateTheHarnessCap(t *testing.T) {
	t.Setenv(envClaudeToolTimeout, "")
	c := startDaemon(t)
	for harness, cap := range map[string]string{"claude": "120", "codex": "30"} {
		cs := connectAs(t, c, harness, harness+"-a")
		res, err := cs.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, tl := range res.Tools {
			if tl.Name == "inbox" && !strings.Contains(tl.Description, "wait_seconds max "+cap+".") {
				t.Errorf("%s: description %q", harness, tl.Description)
			}
		}
		out, isErr := call(t, cs, "inbox", map[string]any{"wait_seconds": 121})
		if !isErr || !strings.Contains(out, "between 0 and "+cap) {
			t.Errorf("%s: wait_seconds 121 = %v %s", harness, isErr, out)
		}
	}
}

// F4: a label new here that finds no mail while the room holds earlier
// messages is told, in the result's note.
func TestMCPInboxOfANewLabelSaysEarlierMessagesExist(t *testing.T) {
	c := startDaemon(t)
	a := connect(t, c, "alice")
	agentID(t, a)
	ok(t, a, "send", map[string]any{"text": "before bob"})
	b := connect(t, c, "bob")
	agentID(t, b)
	out := ok(t, b, "inbox", nil)
	if !strings.Contains(out, "bob is new here; 1 earlier message is in inbox (recent: 20, with room).") {
		t.Fatalf("bob's first inbox: %s", out)
	}
}
