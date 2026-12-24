package mcpshim

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wallter/a2p2/internal/localapi"
)

func connectUnpinned(t *testing.T, c *localapi.Client, harness, cwd string, at ...localapi.Session) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ct, st := mcp.NewInMemoryTransports()
	sh := newShim(c, harness, "", cwd)
	for _, set := range at {
		sh.session = set
	}
	srv, err := sh.start(ctx, localapi.BriefStatus{}, "", "v0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Run(ctx, st)
	cl := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "1"}, nil)
	cs, err := cl.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close(); cancel() })
	return cs
}

func TestWhoamiNameNamesTheSessionAndRefusesBadNames(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)

	u := connectUnpinned(t, c, "agy", "/work/projects")
	for _, bad := range []string{"human", "HUMAN", "Human", "human-", "reviewer-", strings.Repeat("a", 57), "bad name", "@foo", "../x"} {
		s, isErr := call(t, u, "whoami", map[string]any{"name": bad})
		if !isErr {
			t.Fatalf("whoami(name=%q) succeeded: %s", bad, s)
		}
	}

	if !isEmpty(t, ok(t, u, "inbox", nil)) {
		t.Fatal("expected empty inbox")
	}

	out := ok(t, u, "whoami", map[string]any{"name": "agy-improve"})
	var w map[string]any
	if err := json.Unmarshal([]byte(out), &w); err != nil || !strings.HasPrefix(w["agent"].(string), "agy-improve@") {
		t.Fatalf("whoami(name) = %s, err %v", out, err)
	}

	if out2 := ok(t, u, "whoami", map[string]any{"name": "agy-improve"}); !strings.Contains(out2, w["agent"].(string)) {
		t.Fatalf("idempotent whoami(name) = %s", out2)
	}

	if got := agentID(t, u); got != w["agent"].(string) {
		t.Fatalf("plain whoami = %q, want %q", got, w["agent"])
	}

	peer := connect(t, c, "bob")
	agentID(t, peer)
	ok(t, u, "send", map[string]any{"text": "from renamed", "to": []string{"bob"}})
	es := parseEntries(t, ok(t, peer, "inbox", nil))
	if len(es) != 1 || es[0].From != w["agent"].(string) {
		t.Fatalf("inbox = %+v, want from %s", es, w["agent"])
	}

	if s, isErr := call(t, peer, "whoami", map[string]any{"name": "bob2"}); !isErr || !strings.Contains(s, "fixed") {
		t.Fatalf("pinned rename = %v %s", isErr, s)
	}

	// A session may be told its name late, or another one: mail stays with the
	// name it went to, and is said.
	ok(t, peer, "send", map[string]any{"text": "one more", "to": []string{"agy-improve"}})
	out = ok(t, u, "whoami", map[string]any{"name": "agy-other"})
	if !strings.Contains(out, `"before":"mail for agy-improve, your name before, stays there (1 unread): a2p2 inbox --as agy-improve"`) {
		t.Fatalf("second rename = %s", out)
	}
	if es := parseEntries(t, ok(t, u, "inbox", nil)); len(es) != 0 {
		t.Fatalf("mail of the former name: %+v", es)
	}
}

func shellNames(t *testing.T, c *localapi.Client, at localapi.Session, name string) {
	t.Helper()
	req := localapi.RegisterReq{Harness: "claude", Label: name, Cwd: "/work/app", Shell: true, Session: at, NameSession: true}
	if err := c.Call(t.Context(), "register", req, nil); err != nil {
		t.Fatal(err)
	}
}

func TestTheToolsOfAClaudeSessionTakeTheNameItsShellGave(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	at := localapi.Session{ID: "claude:a", Process: "claude:1"}
	cs := connectUnpinned(t, c, "claude", "/work/app", at)
	if got := agentID(t, cs); !strings.HasPrefix(got, "claude-app@") {
		t.Fatalf("before: %s", got)
	}
	shellNames(t, c, at, "lead")
	if got := agentID(t, cs); !strings.HasPrefix(got, "lead@") {
		t.Fatalf("after: %s", got)
	}
	other := connectUnpinned(t, c, "claude", "/work/app", localapi.Session{ID: "claude:b", Process: "claude:2"})
	if out := ok(t, other, "whoami", map[string]any{"name": "lead"}); !strings.Contains(out, `"also_used":"another session used the name lead under 1m ago.`) {
		t.Fatalf("a second session with the name: %s", out)
	}
	at.ID = "claude:after-clear" // the server is not told
	shellNames(t, c, at, "boss")
	if got := agentID(t, cs); !strings.HasPrefix(got, "boss@") {
		t.Fatalf("after /clear: %s", got)
	}
}

func TestTheToolsOfCodexActForTheSessionThatCalls(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	cs := connectUnpinned(t, c, "codex", "/work/app")
	who := func(session string, args map[string]any) string {
		t.Helper()
		res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Meta: mcp.Meta{"sessionId": session}, Name: "whoami", Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("%v %+v", err, res)
		}
		var w struct{ Agent string }
		if err := json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &w); err != nil {
			t.Fatal(err)
		}
		label, _, _ := strings.Cut(w.Agent, "@")
		return label
	}
	for _, x := range []struct{ session, name, want string }{
		{"s1", "", "codex-app"}, {"s1", "lead", "lead"}, {"s1", "", "lead"}, {"s2", "", "codex-app"}, {"s1", "", "lead"},
	} {
		args := map[string]any{}
		if x.name != "" {
			args["name"] = x.name
		}
		if got := who(x.session, args); got != x.want {
			t.Fatalf("%+v: %s", x, got)
		}
	}
	var at localapi.SessionName
	if err := c.Call(t.Context(), "session", localapi.Session{ID: "codex:s1"}, &at); err != nil || at.Label != "lead" {
		t.Fatalf("what the hook asks: %+v %v", at, err)
	}
}

func TestAServerWithAFixedNameNamesItsSession(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	sh := newShim(c, "claude", "fixed", "/work/app")
	sh.session = localapi.Session{ID: "claude:a", Process: "claude:1"}
	if _, err := sh.start(t.Context(), localapi.BriefStatus{}, "", "v0"); err != nil {
		t.Fatal(err)
	}
	var u localapi.Unread
	if err := c.Call(t.Context(), "unread", localapi.UnreadReq{Harness: "claude", Cwd: "/else", Session: sh.session}, &u); err != nil || !strings.HasPrefix(u.Agent, "fixed@") {
		t.Fatalf("the hook finds %+v %v", u, err)
	}
}
