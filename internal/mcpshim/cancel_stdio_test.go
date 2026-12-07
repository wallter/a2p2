package mcpshim

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wallter/a2p2/internal/daemon"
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

// gatedHome is an a2p2 home whose socket is a proxy to the daemon of
// home. The first inbox answer that lists an entry is held: the proxy
// sends on held, and writes the answer only once release is closed.
func gatedHome(t *testing.T, home string) (gated string, held <-chan struct{}, release chan struct{}) {
	t.Helper()
	gated, err := os.MkdirTemp(sockTemp(), "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(gated) })
	// The daemon's local key, if it keeps one, so the shim presents it.
	if key, err := os.ReadFile(filepath.Join(home, "local.key")); err == nil {
		if err := os.WriteFile(filepath.Join(gated, "local.key"), key, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ln, err := net.Listen("unix", daemon.SockPath(gated))
	if err != nil {
		t.Fatal(err)
	}
	h, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	up := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", daemon.SockPath(home))
	}}}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rq, _ := http.NewRequestWithContext(context.WithoutCancel(r.Context()), r.Method, "http://a2p2"+r.URL.Path, r.Body)
		rq.Header = r.Header.Clone()
		res, err := up.Do(rq)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		if r.URL.Path == "/v1/inbox" {
			var v localapi.InboxResp
			if json.Unmarshal(out, &v) == nil && len(v.Entries) > 0 {
				first := false
				once.Do(func() { first = true })
				if first {
					close(h)
					<-release
				}
			}
		}
		w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
		w.WriteHeader(res.StatusCode)
		w.Write(out)
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return gated, h, release
}

// [D3, D76] An inbox call the client cancels after the daemon has
// produced its page, and before the shim returns it, leaves the page
// unread, on MCP 2025-11-25 and 2026-07-28. The built shim runs over
// stdio as a harness launches it, against a proxy that holds the
// daemon's first non-empty inbox answer until the client has cancelled.
// From 2026-07-28 the MCP Go SDK (1.9.0) drops the answer to a cancelled
// call; with 2025-11-25 it is still written, and the client, having
// cancelled, discards it. The wire is logged and checked for each.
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
		gated, held, release := gatedHome(t, home)
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		cmd := exec.Command(bin, "mcp", "--harness", "test", "--name", "reader-"+strings.ReplaceAll(rev, "-", ""))
		cmd.Env = append(os.Environ(), "A2P2_HOME="+gated, "HOME="+t.TempDir(), "CLAUDE_PROJECT_DIR=")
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
		if _, err := tool(ctx, map[string]any{"peek": true}); err != nil { // registered
			t.Fatal(err)
		}
		from := w.mark()
		call, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() {
			_, err := tool(call, map[string]any{"wait_seconds": 10})
			done <- err
		}()
		id := bob.send(localapi.SendReq{Text: "for whoever reads it"})
		select {
		case <-held: // the daemon has produced a page holding the message
		case <-time.After(15 * time.Second):
			t.Fatalf("%s: no page was produced", rev)
		}
		stop()
		callErr := <-done
		time.Sleep(300 * time.Millisecond) // the cancel reaches the shim
		close(release)
		time.Sleep(500 * time.Millisecond) // an answer, if any, reaches the log
		onWire := w.answered(from)
		if callErr == nil {
			t.Fatalf("%s: the call was not cancelled", rev)
		}
		if rev == "2026-07-28" && onWire {
			t.Errorf("%s: the answer to the cancelled call was written", rev)
		}
		var p heldPage
		s, err := tool(ctx, map[string]any{"seen": ""})
		if err != nil || json.Unmarshal([]byte(s), &p) != nil || !slices.Equal(ids(p), []string{id}) {
			t.Fatalf("%s: after the cancel the page is not unread: %v %s", rev, err, s)
		}
		t.Logf("%s: cancelled after the page was produced; answer on the wire %v; the page came again", rev, onWire)
		if _, err := tool(ctx, map[string]any{"peek": true, "seen": p.Seen}); err != nil {
			t.Fatal(err)
		}
		cs.Close()
		cancel()
	}
}
