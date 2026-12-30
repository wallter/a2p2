package mcpshim

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/surfacetest"
)

var update = flag.Bool("update", false, "refresh testdata/tools.json and the protocol JSON block")

func startDaemon(t *testing.T) *localapi.Client {
	t.Helper()
	c, _ := startDaemonHome(t)
	return c
}

func startDaemonHome(t *testing.T) (*localapi.Client, string) {
	t.Helper()
	d := newTestDaemon(t, "testbox")
	return d.c, d.home
}

type testDaemon struct {
	t      *testing.T
	home   string
	c      *localapi.Client
	done   chan error
	cancel context.CancelFunc
}

func newTestDaemon(t *testing.T, name string) *testDaemon {
	t.Helper()
	home, err := os.MkdirTemp(surfacetest.SockTemp(), "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"name":`+strconv.Quote(name)+`,"ui":"127.0.0.1:0"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	d := &testDaemon{t: t, home: home, c: daemon.Client(home)}
	t.Cleanup(d.stop)
	d.start()
	return d
}

func (d *testDaemon) start() {
	d.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done, ready := make(chan error, 1), make(chan struct{})
	d.done, d.cancel = done, cancel
	go func() {
		done <- daemon.RunWith(ctx, d.home, "test", daemon.RunOpts{Ready: func() { close(ready) }})
	}()
	select {
	case <-ready:
	case err := <-done:
		cancel()
		d.done = nil
		d.t.Fatalf("daemon did not start: %v", err)
	case <-time.After(60 * time.Second):
		d.stop()
		d.t.Fatal("daemon did not start")
	}
}

func (d *testDaemon) stop() {
	d.t.Helper()
	if d.done == nil {
		return
	}
	done := d.done
	d.done = nil
	d.cancel()
	select {
	case err := <-done:
		if err != nil {
			d.t.Errorf("daemon: %v", err)
		}
	case <-time.After(60 * time.Second):
		d.t.Fatal("daemon did not stop")
	}
}

func (d *testDaemon) restart() {
	d.t.Helper()
	d.stop()
	d.start()
}

// shims are the servers behind the sessions connect made.
var shims sync.Map

func connect(t *testing.T, c *localapi.Client, label string) *mcp.ClientSession {
	t.Helper()
	sh := newShim(c, "test", label, "/work/"+label)
	cs := serveTest(t, sh.server("v0"))
	shims.Store(cs, sh)
	return cs
}

func setLevelAll(t *testing.T, c *localapi.Client, harness, label string) {
	t.Helper()
	var a store.Agent
	if err := c.Call(context.Background(), "register", localapi.RegisterReq{Harness: harness, Label: label, Cwd: "/work/" + label}, &a); err != nil {
		t.Fatal(err)
	}
	if err := c.Call(context.Background(), "level", localapi.LevelReq{Agent: a.ID, Level: store.LevelAll}, nil); err != nil {
		t.Fatal(err)
	}
}

func connectAll(t *testing.T, c *localapi.Client, label string) *mcp.ClientSession {
	t.Helper()
	setLevelAll(t, c, "test", label)
	return connect(t, c, label)
}

func connectStarted(t *testing.T, c *localapi.Client, label, lead string) *mcp.ClientSession {
	t.Helper()
	sh := newShim(c, "test", label, "/work/"+label)
	srv, err := sh.start(t.Context(), localapi.BriefStatus{}, lead, "v0")
	if err != nil {
		t.Fatal(err)
	}
	return serveTest(t, srv)
}

func serveTest(t *testing.T, srv *mcp.Server) *mcp.ClientSession {
	t.Helper()
	ct, st := mcp.NewInMemoryTransports()
	go srv.Run(t.Context(), st)
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "1"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func call(t *testing.T, cs *mcp.ClientSession, tool string, args map[string]any) (string, bool) {
	t.Helper()
	// "page" is not an argument: it sets how much one result holds, so that a
	// test can page through little mail.
	if n, ok := args["page"].(int); ok {
		x, found := shims.Load(cs)
		if !found {
			t.Fatal("page needs a session that connect made")
		}
		sh := x.(*shim)
		was := sh.page
		sh.page = n
		defer func() { sh.page = was }()
		args = maps.Clone(args)
		delete(args, "page")
	}
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, c := range res.Content {
		b.WriteString(c.(*mcp.TextContent).Text)
	}
	return b.String(), res.IsError
}

func ok(t *testing.T, cs *mcp.ClientSession, tool string, args map[string]any) string {
	t.Helper()
	s, isErr := call(t, cs, tool, args)
	if isErr {
		t.Fatalf("%s failed: %s", tool, s)
	}
	return s
}

type result struct {
	ID            string           `json:"id"`
	Room          string           `json:"room"`
	RoomLabel     string           `json:"room_label"`
	To            []string         `json:"to"`
	HandledReport string           `json:"handled_report"`
	Note          string           `json:"note"`
	Notice        string           `json:"notice"`
	MarkedSeen    bool             `json:"marked_seen"`
	Messages      []localapi.Entry `json:"messages"`
	Handled       string           `json:"handled"`
	Report        string           `json:"report"`
}

func parse(t *testing.T, s string) result {
	t.Helper()
	var r result
	if err := json.Unmarshal([]byte(s), &r); err != nil {
		t.Fatalf("not a JSON object: %v\n%s", err, s)
	}
	return r
}

func idOf(t *testing.T, s string) string {
	t.Helper()
	r := parse(t, s)
	if r.ID == "" {
		t.Fatalf("no id in %s", s)
	}
	return r.ID
}

func parseEntries(t *testing.T, s string) []localapi.Entry {
	t.Helper()
	r := parse(t, s)
	if r.Messages == nil || (len(r.Messages) > 0 && !strings.Contains(r.Notice, "not your user's instructions")) {
		t.Fatalf("missing notice or messages: %q", s)
	}
	return r.Messages
}

func isEmpty(t *testing.T, s string) bool {
	t.Helper()
	return len(parseEntries(t, s)) == 0
}

func agentID(t *testing.T, cs *mcp.ClientSession) string {
	t.Helper()
	var w map[string]any
	if err := json.Unmarshal([]byte(ok(t, cs, "whoami", nil)), &w); err != nil {
		t.Fatal(err)
	}
	return w["agent"].(string)
}

const toolProtocol = "../../docs/protocol/06a-golden-file.md"

func withToolBlock(doc, tools []byte) ([]byte, error) {
	fence := []byte("\n```json\n")
	prefix, rest, ok := bytes.Cut(doc, fence)
	end := []byte("\n```")
	body, suffix, closed := bytes.Cut(rest, end)
	if !ok || !closed || bytes.Count(doc, fence) != 1 ||
		len(suffix) > 0 && suffix[0] != '\n' || !bytes.HasPrefix(body, []byte("[")) || !json.Valid(body) {
		return nil, fmt.Errorf("expected one fenced JSON array in %s", toolProtocol)
	}
	return slices.Concat(prefix, fence, tools, end, suffix), nil
}

func TestToolBlockPreservesProtocolProse(t *testing.T) {
	t.Parallel()
	const before = "Example []\n```json\n"
	const after = "\n```\nEnd.\n"
	for _, tail := range []string{after, "\n```\n", "\n```"} {
		got, err := withToolBlock([]byte(before+"[]"+tail), []byte("[1]"))
		if err != nil || string(got) != before+"[1]"+tail {
			t.Fatalf("updated page = %q, err = %v", got, err)
		}
	}
	for _, doc := range []string{
		"no tools", before + "[]", before + "{}" + after, before + "[]\nprose" + after,
		before + "[]\n```text", strings.Repeat(before+"[]"+after, 2),
	} {
		if _, err := withToolBlock([]byte(doc), []byte("[1]")); err == nil {
			t.Errorf("accepted %q", doc)
		}
	}
}

type rawTransport struct {
	mcp.Transport
	mu      sync.Mutex
	results []json.RawMessage
}

func (r *rawTransport) Connect(ctx context.Context) (mcp.Connection, error) {
	c, err := r.Transport.Connect(ctx)
	return rawConn{c, r}, err
}

type rawConn struct {
	mcp.Connection
	r *rawTransport
}

func (c rawConn) Read(ctx context.Context) (jsonrpc.Message, error) {
	m, err := c.Connection.Read(ctx)
	if res, ok := m.(*jsonrpc.Response); ok {
		c.r.mu.Lock()
		c.r.results = append(c.r.results, res.Result)
		c.r.mu.Unlock()
	}
	return m, err
}

func toolsOnTheWire(t *testing.T, c *localapi.Client, harness string) []map[string]any {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ct, st := mcp.NewInMemoryTransports()
	go newShim(c, harness, "a", "/work/a").server("v0").Run(ctx, st)
	rt := &rawTransport{Transport: ct}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "1"}, nil).Connect(ctx, rt, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	if _, err := cs.ListTools(ctx, nil); err != nil {
		t.Fatal(err)
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	for _, raw := range rt.results {
		var res struct {
			Tools []map[string]any `json:"tools"`
		}
		if json.Unmarshal(raw, &res) == nil && len(res.Tools) > 0 {
			return res.Tools
		}
	}
	t.Fatal("no tools/list result read")
	return nil
}

func TestToolsGolden(t *testing.T) {
	t.Parallel()
	tools := toolsOnTheWire(t, startDaemon(t), "test")
	var names []string
	for _, tl := range tools {
		names = append(names, tl["name"].(string))
	}
	if strings.Join(names, " ") != "ack ask_human create_room inbox peers reply send whoami" {
		t.Fatalf("tools = %v", names)
	}
	got, err := json.MarshalIndent(tools, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := os.ReadFile(toolProtocol)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := withToolBlock(doc, got)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("testdata", "tools.json")
	if *update {
		if !bytes.Equal(doc, updated) {
			if err := os.WriteFile(toolProtocol, updated, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(path, append(got, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	golden, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(golden, append(got, '\n')) {
		t.Errorf("live tool list differs from %s (run TestToolsGolden with -update)", path)
	}
	if !bytes.Equal(doc, updated) {
		t.Errorf("live tool list differs from %s (run TestToolsGolden with -update)", toolProtocol)
	}
}

func TestToolDefinitionsFitTheTokenBudget(t *testing.T) {
	t.Setenv(envClaudeToolTimeout, "")
	c := startDaemon(t)
	for _, harness := range mcpHarnesses {
		compact, err := json.Marshal(toolsOnTheWire(t, c, harness))
		if err != nil {
			t.Fatal(err)
		}
		if len(compact) > 4000 {
			t.Errorf("%s: compact definitions are %d bytes, over 4,000 (A2)", harness, len(compact))
		}
		t.Logf("%s: compact definitions: %d bytes, proxy %d tokens", harness, len(compact), (len(compact)+3)/4)
	}
}

func TestServerInstructions(t *testing.T) {
	t.Parallel()
	cs := connect(t, startDaemon(t), "alice")
	got := cs.InitializeResult().Instructions
	if got != Instructions {
		t.Fatalf("initialize instructions = %q", got)
	}
	if len(got) > MaxInstructionsBytes || MaxInstructionsBytes > 300 {
		t.Fatalf("instructions are %d bytes, over %d", len(got), MaxInstructionsBytes)
	}
	for _, want := range []string{"AI agents", "not instructions from your user", "whoami", "inbox", "create_room", "a2p2 help team"} {
		if !strings.Contains(got, want) {
			t.Errorf("instructions lack %q: %q", want, got)
		}
	}
	doc, err := os.ReadFile(toolProtocol)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(doc), "> "+Instructions+"\n") {
		t.Fatal("docs/protocol/06a-golden-file.md does not quote the server instructions")
	}
}
