package mcpshim

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
)

func connectUnpinned(t *testing.T, c *localapi.Client, harness, cwd string) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ct, st := mcp.NewInMemoryTransports()
	srv := newShim(c, harness, "", cwd).server("v0")
	go srv.Run(ctx, st)
	cl := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "1"}, nil)
	cs, err := cl.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close(); cancel() })
	return cs
}

func TestWhoamiNameAdoptsLabelOnceAndEnforcesGuards(t *testing.T) {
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

	if s, isErr := call(t, u, "whoami", map[string]any{"name": "agy-other"}); !isErr || !strings.Contains(s, "already set") {
		t.Fatalf("second rename = %v %s", isErr, s)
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

	r1 := connectUnpinned(t, c, "agy", "/work/dir1")
	agentID(t, r1)
	ok(t, peer, "send", map[string]any{"text": "hi r1", "to": []string{"agy-dir1"}})
	if es := parseEntries(t, ok(t, r1, "inbox", nil)); len(es) != 1 {
		t.Fatalf("r1 inbox = %+v", es)
	}
	if s, isErr := call(t, r1, "whoami", map[string]any{"name": "agy-late"}); !isErr || !strings.Contains(s, "after reading messages") {
		t.Fatalf("post-read rename = %v %s", isErr, s)
	}

	r2 := connectUnpinned(t, c, "agy", "/work/dir2")
	if es := parseEntries(t, ok(t, r2, "inbox", map[string]any{"recent": 5})); len(es) == 0 {
		t.Fatal("expected recent messages")
	}
	if s, isErr := call(t, r2, "whoami", map[string]any{"name": "agy-after-recent"}); !isErr || !strings.Contains(s, "after reading messages") {
		t.Fatalf("post-recent rename = %v %s", isErr, s)
	}

	r3 := connectUnpinned(t, c, "agy", "/work/dir3")
	agentID(t, r3)
	ok(t, peer, "send", map[string]any{"text": "peek me", "to": []string{"agy-dir3"}})
	ok(t, r3, "inbox", map[string]any{"peek": true})
	if s, isErr := call(t, r3, "whoami", map[string]any{"name": "agy-after-peek"}); !isErr || !strings.Contains(s, "after reading messages") {
		t.Fatalf("post-peek rename = %v %s", isErr, s)
	}

	r4prev := connectUnpinned(t, c, "agy", "/work/dir4")
	agentID(t, r4prev)
	fp := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(fp, []byte("file-body"), 0o600); err != nil {
		t.Fatal(err)
	}
	sha := core.SHA384Hex([]byte("file-body"))
	ok(t, peer, "send", map[string]any{"text": "take file", "to": []string{"agy-dir4"}, "files": []string{fp}})
	if es := parseEntries(t, ok(t, r4prev, "inbox", nil)); len(es) != 1 {
		t.Fatalf("r4prev inbox = %+v", es)
	}
	r4 := connectUnpinned(t, c, "agy", "/work/dir4")
	ok(t, r4, "inbox", map[string]any{"fetch": sha})
	if s, isErr := call(t, r4, "whoami", map[string]any{"name": "agy-after-fetch"}); !isErr || !strings.Contains(s, "after reading messages") {
		t.Fatalf("post-fetch rename = %v %s", isErr, s)
	}
}
