package mcpshim

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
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

func TestZeroWaitCapStillChecksRequestedWait(t *testing.T) {
	in := inboxIn{Peek: true, WaitSeconds: 30}
	if _, err := in.prepare(0); err == nil || !strings.Contains(err.Error(), "omit wait_seconds") {
		t.Fatalf("peek with wait: %v", err)
	}
	in = inboxIn{WaitSeconds: 30}
	if _, err := in.prepare(0); err != nil || in.WaitSeconds != 0 {
		t.Fatalf("unread wait = %d, err = %v", in.WaitSeconds, err)
	}
}

func TestInboxToolDescriptionStatesTheHarnessCapAndNegativeWaitsAreRefused(t *testing.T) {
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
		// D107: only a negative wait is a refusal; one over the cap is
		// taken as the cap (TestInboxWaitsOverTheCapTakeTheCapSaysNothing).
		out, isErr := call(t, cs, "inbox", map[string]any{"wait_seconds": -1})
		if !isErr || !strings.Contains(out, "between 0 and "+cap) {
			t.Errorf("%s: wait_seconds -1 = %v %s", harness, isErr, out)
		}
	}
}

// D107: a wait over the harness's cap is taken as the cap and said
// nowhere: the answer says how long it waited, which is all it ever did.
// A negative wait is still a refusal. Here Claude Code's tool timeout is
// 11 s, so the cap is 1 s: a wait of 121 s is taken as 1 s.
func TestInboxWaitsOverTheCapTakeTheCapSaysNothing(t *testing.T) {
	t.Setenv(envClaudeToolTimeout, "11000")
	c := startDaemon(t)
	cs := connectAs(t, c, "claude", "claude-a")
	agentID(t, cs)
	start := time.Now()
	out, isErr := call(t, cs, "inbox", map[string]any{"wait_seconds": 121})
	if isErr {
		t.Fatalf("wait_seconds 121 was refused: %s", out)
	}
	if took := time.Since(start); took < time.Second || took > 30*time.Second {
		t.Fatalf("wait_seconds 121 waited %s, want the cap of 1 s", took)
	}
	var r struct {
		Waited bool `json:"waited"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	if !r.Waited {
		t.Fatalf("the answer does not say it waited: %s", out)
	}
	if _, isErr := call(t, cs, "inbox", map[string]any{"wait_seconds": -1}); !isErr {
		t.Fatal("a negative wait was accepted")
	}
	// recent over its cap is taken as the cap the same way.
	ok(t, cs, "send", map[string]any{"text": "a mail for the recent check"})
	if out, isErr := call(t, cs, "inbox", map[string]any{"recent": 600}); isErr {
		t.Fatalf("recent 600 was refused: %s", out)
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
	var page inboxOut
	if err := json.Unmarshal([]byte(out), &page); err != nil || page.Notice != notice {
		t.Fatalf("first result: %s, %v", out, err)
	}
	args, found := strings.CutPrefix(page.Note, "bob is new here; 1 earlier message is in inbox ")
	var query map[string]any
	if !found || json.Unmarshal([]byte(strings.TrimSuffix(args, ".")), &query) != nil ||
		len(query) != 2 || query["room"] != "local" || query["recent"] != float64(20) {
		t.Fatalf("missing history example: %s", out)
	}
	if next := ok(t, b, "inbox", nil); next != `{"messages":[]}` {
		t.Fatalf("repeated tip: %s", next)
	}
	if history := ok(t, b, "inbox", query); !strings.Contains(history, "before bob") {
		t.Fatalf("suggested call: %s", history)
	}
	if fresh := ok(t, connect(t, c, "bob"), "inbox", nil); fresh != out {
		t.Fatalf("new session lost the tip: %s", fresh)
	}
}

// A budget can hide a tip. Keep it available until a reply includes it.
func TestEarlierTipRespectsBudgetAndChanges(t *testing.T) {
	var count atomic.Int32
	count.Store(2)
	c := fakeDaemon(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]int32{"earlier": count.Load()})
	}))
	sh := newShim(c, "test", "reader", "/work")
	sh.id = "reader@12345678"
	read := func(room string, budget int, wantTip bool) {
		t.Helper()
		raw, err := sh.inbox(t.Context(), inboxIn{Room: room, MaxBytes: budget})
		var page inboxOut
		if err != nil || len(raw) > budget || json.Unmarshal([]byte(raw), &page) != nil ||
			(page.Note != "") != wantTip || (page.Notice != "") != wantTip {
			t.Fatalf("budget %d, want tip %v: %s %v", budget, wantTip, raw, err)
		}
	}
	long := strings.Repeat("r", 512)
	read(long, 512, false)
	read(long, 2048, true)
	read(long, 2048, false)
	read("local", 512, true)
	read("local", 512, false)
	read("team", 512, true)
	count.Store(1)
	read("team", 512, true)
	read("team", 512, false)
	sh.id = "reviewer@12345678"
	read("team", 512, true)
}
