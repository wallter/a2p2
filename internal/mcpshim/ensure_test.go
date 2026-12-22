package mcpshim

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// ensured connects a session whose tool calls start the daemon with start.
func ensured(t *testing.T, d *testDaemon, start func() error) (*mcp.ClientSession, *atomic.Int32) {
	t.Helper()
	sh := newShim(d.c, "test", "a", "/work/a")
	calls := new(atomic.Int32)
	sh.ensureDaemon = func(context.Context) error { calls.Add(1); return start() }
	return serveTest(t, sh.server("v0")), calls
}

func TestAToolCallAfterAStopStartsTheDaemonAndIsAnswered(t *testing.T) {
	t.Parallel()
	d := newTestDaemon(t, "testbox")
	cs, _ := ensured(t, d, func() error {
		if d.done == nil {
			d.start()
		}
		return nil
	})
	if s, isErr := call(t, cs, "whoami", nil); isErr {
		t.Fatal(s)
	}
	d.stop()
	if s, isErr := call(t, cs, "inbox", nil); isErr {
		t.Fatalf("after the stop: %s", s)
	}
}

func TestAToolCallThatCannotStartTheDaemonSaysWhy(t *testing.T) {
	t.Parallel()
	d := newTestDaemon(t, "testbox")
	cs, _ := ensured(t, d, func() error {
		return &localapi.Error{Code: node.ErrorUnavailable, Retryable: true, Msg: "could not start it: disk full"}
	})
	if r := refusal(t, cs, "whoami", nil); r.Code != node.ErrorUnavailable || !strings.Contains(r.Error, "disk full") {
		t.Fatalf("%+v", r)
	}
}

func TestAnInboxWaitCutShortByAStopDoesNotStartTheDaemonAgain(t *testing.T) {
	t.Parallel()
	d := newTestDaemon(t, "testbox")
	cs, calls := ensured(t, d, func() error { return nil })
	id := agentID(t, cs)
	label, _, _ := strings.Cut(id, "@")
	before := calls.Load()
	ended := make(chan localapi.Refusal, 1)
	go func() { ended <- refusal(t, cs, "inbox", map[string]any{"wait_seconds": 30}) }()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		var st localapi.Status
		if err := d.c.Call(t.Context(), "status", localapi.StatusReq{LocalAgent: label}, &st); err != nil {
			t.Fatal(err)
		}
		if len(st.Agents) > 0 && st.Agents[0].Listening {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the tool call never waited")
		}
	}
	d.stop()
	if r := <-ended; r.Code != node.ErrorUnavailable {
		t.Fatalf("%+v", r)
	}
	if n := calls.Load() - before; n != 1 {
		t.Fatalf("one tool call asked for the daemon %d times", n)
	}
}
