package mcpshim

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wallter/a2p2/internal/localapi"
)

// wire is the client's log of the messages it read and wrote.
type wire struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (w *wire) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

// mark is where the log ends now.
func (w *wire) mark() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Len()
}

// answered says whether, after from, the client wrote a tools/call with
// wait_seconds and read an answer to that request id.
func (w *wire) answered(from int) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	var id string
	for line := range strings.Lines(w.b.String()[from:]) {
		dir, msg, _ := strings.Cut(line, ": ")
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
			Result json.RawMessage `json:"result"`
		}
		if json.Unmarshal([]byte(msg), &m) != nil {
			continue
		}
		switch {
		case dir == "write" && m.Method == "tools/call" && m.Params.Arguments["wait_seconds"] != nil:
			id = string(m.ID)
		case dir == "read" && id != "" && string(m.ID) == id && m.Result != nil:
			return true
		}
	}
	return false
}

// [D3, D76] An inbox call the client cancels never confirms what it read,
// whether its answer reaches the wire or not. From MCP 2026-07-28 the SDK
// (1.9.0) drops the answer to a cancelled call; with 2025-11-25 the answer
// is still written, but a client that cancelled discards it. Either way
// the model never had the page's seen, so the message stays unread. The
// built shim runs over stdio as a harness launches it; the cancel lands
// at several delays after the message arrives (the read and the cancel
// race, so each attempt checks the outcome it got), and the wire is
// logged, so what each revision did is visible.
func TestACancelledInboxCallLeavesItsPageUnreadOnEachRevision(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := filepath.Join(t.TempDir(), "a2p2")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", bin, "github.com/wallter/a2p2/cmd/a2p2").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	c, home := startDaemonHome(t)
	bob := newWriter(t, c, "bob")
	for _, rev := range []string{"2025-11-25", "2026-07-28"} {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		cmd := exec.Command(bin, "mcp", "--harness", "test", "--name", "reader")
		cmd.Env = append(os.Environ(), "A2P2_HOME="+home, "HOME="+t.TempDir(), "CLAUDE_PROJECT_DIR=")
		var w wire
		cl := mcp.NewClient(&mcp.Implementation{Name: "cancel", Version: "1"}, nil)
		cs, err := cl.Connect(ctx, &mcp.LoggingTransport{Transport: &mcp.CommandTransport{Command: cmd}, Writer: &w}, &mcp.ClientSessionOptions{ProtocolVersion: rev})
		if err != nil {
			cancel()
			t.Fatalf("%s: open: %v", rev, err)
		}
		if got := cs.InitializeResult().ProtocolVersion; got != rev {
			t.Fatalf("asked for %s, negotiated %s", rev, got)
		}
		tool := func(ctx context.Context, args map[string]any) (string, error) {
			res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "inbox", Arguments: args})
			if err != nil {
				return "", err
			}
			if res.IsError {
				return "", fmt.Errorf("refused: %v", res.Content)
			}
			return res.Content[0].(*mcp.TextContent).Text, nil
		}
		var outcomes []string
		for _, delay := range []time.Duration{0, time.Millisecond, 3 * time.Millisecond, 10 * time.Millisecond, 50 * time.Millisecond} {
			from := w.mark()
			call, stop := context.WithCancel(ctx)
			done := make(chan error, 1)
			var got string
			go func() {
				var err error
				got, err = tool(call, map[string]any{"wait_seconds": 10})
				done <- err
			}()
			time.Sleep(200 * time.Millisecond) // the shim is waiting in the daemon
			id := bob.send(localapi.SendReq{Text: fmt.Sprintf("%s after %v", rev, delay)})
			time.Sleep(delay)
			stop()
			callErr := <-done
			time.Sleep(200 * time.Millisecond) // an answer written late reaches the log
			onWire := w.answered(from)
			var peek struct {
				Unread int `json:"unread"`
			}
			s, err := tool(ctx, map[string]any{"peek": true})
			if err != nil || json.Unmarshal([]byte(s), &peek) != nil {
				t.Fatalf("%s: peek: %v %s", rev, err, s)
			}
			// The client returned the page only when the call beat the
			// cancel; otherwise it is unread whatever the wire carried.
			if callErr != nil && peek.Unread != 1 {
				t.Fatalf("%s, cancel %v after the send: the call was cancelled (%v), yet %d unread", rev, delay, callErr, peek.Unread)
			}
			outcome := fmt.Sprintf("%v: cancelled %v, answer on the wire %v, unread %d", delay, callErr != nil, onWire, peek.Unread)
			outcomes = append(outcomes, outcome)
			// Read it whole and confirm it, so the next attempt starts empty.
			var p heldPage
			if s, err := tool(ctx, map[string]any{}); err != nil || json.Unmarshal([]byte(s), &p) != nil || len(p.Messages) != 1 || p.Messages[0].ID != id {
				t.Fatalf("%s: reading it again: %v %s (first call got %q)", rev, err, s, got)
			}
			if _, err := tool(ctx, map[string]any{"peek": true, "seen": p.Seen}); err != nil {
				t.Fatal(err)
			}
		}
		t.Logf("%s: %s", rev, strings.Join(outcomes, "; "))
		cs.Close()
		cancel()
	}
}
