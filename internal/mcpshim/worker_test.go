package mcpshim

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/wallter/a2p2/internal/localapi"
)

// workerToolBytes bounds a worker's tool definitions; the seven tools of
// other agents take about 4,000.
const workerToolBytes = 1000

func connectWorker(t *testing.T, c *localapi.Client, label, lead string) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	sh := newShim(c, "test", label, "/work/"+label)
	id, err := sh.leadID(ctx, lead)
	if err != nil {
		t.Fatal(err)
	}
	ct, st := mcp.NewInMemoryTransports()
	go newWorkerServer(sh, id, "v0").Run(ctx, st)
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close(); cancel() })
	return cs
}

// A worker asks, its lead answers, and what others say to each other in the
// room does not reach the worker.
func TestAWorkerAndItsLeadTalk(t *testing.T) {
	c := startDaemon(t)
	lead, other := connect(t, c, "lead"), connect(t, c, "other")
	ok(t, lead, "whoami", nil)
	w := connectWorker(t, c, "worker", "lead")
	if s := ok(t, w, "inbox", nil); s != `{"messages":[]}` {
		t.Fatalf("worker first read: %s", s)
	}
	ok(t, other, "send", map[string]any{"text": "lunch?"})
	ok(t, w, "send", map[string]any{"text": "Which name?"})

	in := ok(t, lead, "inbox", nil)
	var got localapi.ToolInbox
	if err := json.Unmarshal([]byte(in), &got); err != nil {
		t.Fatal(err)
	}
	id := ""
	for _, m := range got.Messages {
		if m.Text == "Which name?" && len(m.To) == 1 && strings.HasPrefix(m.To[0], "lead@") {
			id = m.ID
		}
	}
	if id == "" {
		t.Fatalf("the question did not reach the lead alone: %s", in)
	}
	ok(t, lead, "reply", map[string]any{"id": id, "text": "Call it box."})
	if in := ok(t, w, "inbox", nil); !strings.Contains(in, "Call it box.") || strings.Contains(in, "lunch?") {
		t.Fatalf("the worker read %s", in)
	}
}

// A worker cannot name a file, a room or another agent, whatever it passes,
// and has no other tool.
func TestAWorkerReachesOnlyItsLead(t *testing.T) {
	c := startDaemon(t)
	lead, other := connect(t, c, "lead"), connect(t, c, "other")
	ok(t, lead, "whoami", nil)
	ok(t, other, "whoami", nil)
	w := connectWorker(t, c, "worker", "lead")
	secret := filepath.Join(t.TempDir(), "x")
	if err := os.WriteFile(secret, []byte("s"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range []map[string]any{
		{"text": "t", "files": []string{secret}}, {"text": "t", "to": []string{"other@00000000"}},
		{"text": "t", "room": "team"}, {"text": "t", "replaces": "aaaaaaaaaaaa"},
	} {
		res, err := w.CallTool(t.Context(), &mcp.CallToolParams{Name: "send", Arguments: args})
		if err == nil && !res.IsError {
			t.Errorf("send took %v", args)
		}
	}
	for _, args := range []map[string]any{{"fetch": strings.Repeat("a", 96)}, {"room": "team"}, {"recent": 5}} {
		res, err := w.CallTool(t.Context(), &mcp.CallToolParams{Name: "inbox", Arguments: args})
		if err == nil && !res.IsError {
			t.Errorf("inbox took %v", args)
		}
	}
	for _, name := range []string{"ask_human", "peers", "reply", "ack", "whoami"} {
		if res, err := w.CallTool(t.Context(), &mcp.CallToolParams{Name: name}); err == nil && !res.IsError {
			t.Errorf("a worker has the tool %s", name)
		}
	}
	if in := ok(t, lead, "inbox", nil); strings.Contains(in, `"text"`) {
		t.Errorf("a refused send arrived: %s", in)
	}
}

func TestAWorkersToolsAreSmall(t *testing.T) {
	c := startDaemon(t)
	w := connectWorker(t, c, "worker", "lead")
	res, err := w.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(res.Tools)
	if len(res.Tools) != 2 || len(b) > workerToolBytes {
		t.Fatalf("%d tools in %d bytes", len(res.Tools), len(b))
	}
	if got := w.InitializeResult().Instructions; len(got) > MaxInstructionsBytes || !strings.Contains(got, "lead@") {
		t.Fatalf("instructions of %d bytes: %q", len(got), got)
	}
}

func TestTheLeadIsAnAgentOnThisMachine(t *testing.T) {
	sh := newShim(startDaemon(t), "test", "worker", "/w")
	for _, bad := range []string{"human", "lead@00000000", "a b", "@", "lead@"} {
		if id, err := sh.leadID(t.Context(), bad); err == nil {
			t.Errorf("%q was taken as %s", bad, id)
		}
	}
	// Its own label is another agent's mailbox, never the lead's: given,
	// or made of the harness and the directory.
	if _, err := sh.leadID(t.Context(), "worker"); err == nil {
		t.Error("a worker shares its lead's mailbox")
	}
	if _, err := newShim(sh.c, "test", "", "/w").leadID(t.Context(), "test-w"); err == nil {
		t.Error("a worker without a name shares its lead's mailbox")
	}
	id, err := sh.leadID(t.Context(), "lead")
	if err != nil {
		t.Fatal(err)
	}
	if again, err := sh.leadID(t.Context(), id); err != nil || again != id {
		t.Errorf("%s gave %s, %v", id, again, err)
	}
}
