package main

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/sessions"
)

// The input as Claude Code 2.1.358 gives it (captured 2026-12-24).
const promptInput = `{"session_id":"s1","transcript_path":"/t.jsonl","cwd":"/w","permission_mode":"default","hook_event_name":"PermissionRequest","tool_name":"Bash","tool_input":{"command":"make"},"permission_suggestions":[{"type":"addRules"}]}`

func givePromptInput(t *testing.T, in string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = old; r.Close() })
	if _, err := w.WriteString(in); err != nil {
		t.Fatal(err)
	}
	w.Close()
}

// Whatever happens, the hook prints a person's answer or nothing, and exits 0.
func TestThePromptHookPrintsAPersonsAnswerOrNothing(t *testing.T) {
	home := hookHome(t)
	hook := func(entry, in string) string {
		t.Helper()
		t.Setenv("CLAUDE_CODE_ENTRYPOINT", entry)
		t.Setenv("CLAUDE_CONFIG_DIR", "/cfg")
		givePromptInput(t, in)
		out, err := cli(t, "hook", "--harness", "claude", "--event", "PermissionRequest")
		if err != nil {
			t.Fatalf("the hook failed: %v", err)
		}
		return out
	}
	if out := hook("cli", promptInput); out != "" {
		t.Fatalf("without a daemon: %q", out)
	}
	ln, err := net.Listen("unix", daemon.SockPath(home))
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	var answer atomic.Value
	hang := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var a sessions.ClaudeAsk
		if r.URL.Path != localapi.Prefix+"prompt/ask" || json.NewDecoder(r.Body).Decode(&a) != nil ||
			a.Session != "s1" || a.Folder != "/w" || a.Tool != "Bash" || string(a.Input) != `{"command":"make"}` || a.Transcript != "/t.jsonl" || a.Config != "/cfg" {
			t.Errorf("%s: %+v", r.URL.Path, a)
		}
		switch s := answer.Load().(string); s {
		case "error":
			w.WriteHeader(500)
		case "hang":
			close(hang)
			<-r.Context().Done()
		default:
			_, _ = w.Write([]byte(s))
		}
	})}
	defer srv.Close()
	go srv.Serve(ln)
	for reply, want := range map[string]string{`{"verdict":"once"}`: `"behavior":"allow"`, `{"verdict":"deny"}`: `"behavior":"deny"`,
		`{}`: "", `{"verdict":"always"}`: "", `not json`: "", `error`: ""} {
		answer.Store(reply)
		if out := hook("cli", promptInput); want == "" && out != "" || !strings.Contains(out, want) || out != "" && !json.Valid([]byte(out)) {
			t.Errorf("the daemon answers %s: %q", reply, out)
		}
	}
	answer.Store(`{"verdict":"once"}`)
	calls.Store(0)
	for _, x := range []struct{ entry, in string }{{"sdk-cli", promptInput}, {"", promptInput}, {"cli", "not json"}, {"cli", ""}} {
		if out := hook(x.entry, x.in); out != "" || calls.Load() != 0 {
			t.Errorf("%q %.10q: %q after %d calls", x.entry, x.in, out, calls.Load())
		}
	}
	answer.Store("hang")
	go func() { <-hang; srv.Close() }()
	began := time.Now()
	if out := hook("cli", promptInput); out != "" || time.Since(began) > 5*time.Second {
		t.Errorf("the daemon stopped: %q after %v", out, time.Since(began))
	}
}
