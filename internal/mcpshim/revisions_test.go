package mcpshim

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// Pi uses the CLI. The generic MCP fallback is exercised as "other".
var mcpHarnesses = []string{"codex", "claude", "agy", "opencode", "hermes", "other"}

func buildCLI(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := filepath.Join(t.TempDir(), "a2p2")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.Command("go", "build", "-o", bin, "github.com/wallter/a2p2/cmd/a2p2")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return bin
}

// C8: which MCP revisions the built shim speaks. The binary is built and
// launched as a harness launches it (`a2p2 mcp` over stdio, against a
// daemon in a temporary home); a client opens it with each revision the SDK
// supports and with ones it does not, and the negotiated revision is
// checked. The 2026-07-28 revision opens with server/discover, the older
// ones with initialize; an unknown old revision gets 2025-11-25 (the
// newest initialize revision) and an unknown newer one 2026-07-28. The
// table is logged so it can be recorded with the harness notes.
func TestTheBuiltShimNegotiatesEachSupportedMCPRevision(t *testing.T) {
	bin := buildCLI(t)
	_, home := startDaemonHome(t)
	want := map[string]string{"2099-01-01": "2026-07-28", "2024-01-01": "2025-11-25"}
	revisions := mcp.SupportedProtocolVersions()
	for _, v := range revisions {
		want[v] = v
	}
	var table []string
	for _, v := range append(revisions, "2099-01-01", "2024-01-01") {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		cmd := exec.Command(bin, "mcp", "--harness", "test", "--name", "rev")
		cmd.Env = append(os.Environ(), "A2P2_HOME="+home, "HOME="+t.TempDir(), "CLAUDE_PROJECT_DIR=")
		cl := mcp.NewClient(&mcp.Implementation{Name: "revisions", Version: "1"}, nil)
		cs, err := cl.Connect(ctx, &mcp.CommandTransport{Command: cmd}, &mcp.ClientSessionOptions{ProtocolVersion: v})
		if err != nil {
			cancel()
			t.Fatalf("open with %s: %v", v, err)
		}
		// The SDK exposes server/discover and initialize through the same result.
		if cs.InitializeResult().Instructions != Instructions {
			t.Errorf("asked for %s: server instructions differ", v)
		}
		got := cs.InitializeResult().ProtocolVersion
		tools, err := cs.ListTools(ctx, nil)
		if err != nil || len(tools.Tools) != 7 {
			t.Errorf("%s: tools/list: %v", v, err)
		}
		if got != want[v] {
			t.Errorf("asked for %s: negotiated %s, want %s", v, got, want[v])
		}
		table = append(table, v+" -> "+got)
		cs.Close()
		cancel()
	}
	t.Logf("SDK supports %s; negotiated: %s", strings.Join(revisions, ", "), strings.Join(table, "; "))
}

// A1: the executable's CLI and every MCP configuration share a mailbox
// protocol. Use an SDK client so this runs without installing any harness.
func TestBuiltCLIAndStdioExchangeMailAcrossHarnesses(t *testing.T) {
	bin := buildCLI(t)
	for _, harness := range mcpHarnesses {
		t.Run(harness, func(t *testing.T) {
			c, home := startDaemonHome(t)
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			env := append(os.Environ(), "A2P2_HOME="+home, "HOME="+t.TempDir(), "CLAUDE_PROJECT_DIR=", "A2P2_NAME=")
			command := func(args ...string) *exec.Cmd {
				cmd := exec.CommandContext(ctx, bin, args...)
				cmd.Env = env
				return cmd
			}
			cli := func(out any, args ...string) {
				t.Helper()
				data, err := command(append(args, "--json", "--as", "pi-reader")...).Output()
				if err != nil {
					if exit, ok := err.(*exec.ExitError); ok {
						t.Fatalf("%v: %v: %s", args, err, exit.Stderr)
					}
					t.Fatalf("%v: %v", args, err)
				}
				if err := json.Unmarshal(data, out); err != nil {
					t.Fatalf("%v: %v: %s", args, err, data)
				}
			}
			cl := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
			cs, err := cl.Connect(ctx, &mcp.CommandTransport{Command: command("mcp", "--harness", harness, "--name", "reviewer")}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer cs.Close()
			reviewer := agentID(t, cs)
			tools, err := cs.ListTools(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, tool := range tools.Tools {
				names = append(names, tool.Name)
			}
			if strings.Join(names, " ") != "ack ask_human inbox peers reply send whoami" {
				t.Fatalf("tools: %v", names)
			}
			const text = "review <a&b>\nsecond line 🍊"
			var sent localapi.SendResp
			cli(&sent, "send", "--to", reviewer, text)
			p, _ := readPage(t, cs, map[string]any{"seen": ""})
			if p.Seen == "" || len(p.Messages) != 1 || p.Messages[0].Text != text || p.Messages[0].ID != node.ShortID(sent.ID) {
				t.Fatalf("send %+v, page %+v", sent, p)
			}
			var confirm localapi.ToolInbox
			response := ok(t, cs, "inbox", map[string]any{"seen": p.Seen})
			if err := json.Unmarshal([]byte(response), &confirm); err != nil || confirm.Confirmed != 1 || len(confirm.Messages) != 0 {
				t.Fatalf("confirmation %+v: %v", confirm, err)
			}
			rid := idOf(t, ok(t, cs, "reply", map[string]any{"id": p.Messages[0].ID, "text": "checked"}))
			var inbox localapi.InboxResp
			cli(&inbox, "inbox")
			if len(inbox.Entries) != 1 {
				t.Fatalf("cli inbox: %+v", inbox)
			}
			if e := inbox.Entries[0]; node.ShortID(e.ID) != rid || e.Parent != sent.ID || e.Text != "checked" {
				t.Fatalf("wrong reply: %+v", e)
			}
			var trace localapi.TraceResp
			err = c.Call(ctx, "trace", localapi.IDReq{ID: sent.ID}, &trace)
			if err != nil || len(trace.Handled) != 1 || trace.Handled[0].Agent != reviewer {
				t.Fatalf("trace %+v: %v", trace, err)
			}
		})
	}
}
