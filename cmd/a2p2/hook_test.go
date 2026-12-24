package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/surfacetest"
)

func hookInput(t *testing.T, prompt string) *os.File {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = old; r.Close() })
	defer w.Close()
	if err := json.NewEncoder(w).Encode(map[string]string{"cwd": "project", "prompt": prompt}); err != nil {
		t.Fatal(err)
	}
	return r
}

func hookHome(t *testing.T) string {
	t.Helper()
	dir := surfacetest.TempDir(t, "a2p2")
	home := filepath.Join(dir, "h")
	if err := daemon.PrepareHome(home); err != nil {
		t.Fatal(err)
	}
	t.Setenv("A2P2_HOME", home)
	return home
}

func TestHookAsksOnlyForUnread(t *testing.T) {
	ln, err := net.Listen("unix", daemon.SockPath(hookHome(t)))
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != localapi.Prefix+"unread" {
			t.Errorf("unexpected hook request %s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(localapi.Unread{Agent: "codex-project", Count: 1, Rooms: []localapi.RoomCount{{Label: "team", Count: 1}}})
	})}
	defer srv.Close()
	go srv.Serve(ln)
	hookInput(t, harness.WakePrompt)
	if out, err := cli(t, "hook", "--harness", "codex", "--event", "UserPromptSubmit"); err != nil || calls.Load() != 0 || out != "" {
		t.Fatalf("watcher prompt made %d requests, output %q, error %v", calls.Load(), out, err)
	}
	hookInput(t, "")
	out, err := cli(t, "hook", "--harness", "codex", "--event", "UserPromptSubmit")
	if err != nil || calls.Load() != 1 || !strings.Contains(out, "1 unread in room team for codex-project") {
		t.Fatalf("hook made %d requests, output %q, error %v", calls.Load(), out, err)
	}
}

func TestHookWithoutASocketNeitherStartsADaemonNorReadsStdin(t *testing.T) {
	hookHome(t)
	old := connectDaemon
	t.Cleanup(func() { connectDaemon = old })
	connectDaemon = func(context.Context, string) (*localapi.Client, error) {
		t.Fatal("hook tried to start a daemon")
		return nil, nil
	}
	r := hookInput(t, "")
	out, err := cli(t, "hook", "--harness", "codex", "--event", "UserPromptSubmit")
	if err != nil || out != "" {
		t.Fatalf("hook without a daemon: output %q, error %v", out, err)
	}
	if b, err := io.ReadAll(r); err != nil || len(b) == 0 {
		t.Fatalf("hook read stdin without a socket: remaining %q, error %v", b, err)
	}
}

func TestHookHonorsAsFlagAndEnvForCLIRegisteredAgent(t *testing.T) {
	home := hookHome(t)
	d := newDaemonForCLI(t)
	t.Setenv("A2P2_HOME", home)
	ln, err := net.Listen("unix", daemon.SockPath(home))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: localapi.Handler(d.s, localapi.Info{Version: version})}
	defer srv.Close()
	go srv.Serve(ln)

	if _, _, err := d.run(t, false, "", "inbox", "--as", "worker"); err != nil {
		t.Fatal(err)
	}
	send := func() {
		t.Helper()
		if _, _, err := d.run(t, false, "", "send", "--as", "alice", "--to", "worker", "wake up"); err != nil {
			t.Fatal(err)
		}
	}
	send()
	t.Setenv("A2P2_NAME", "")
	hookInput(t, "")
	out, err := cli(t, "hook", "--harness", "claude", "--event", "UserPromptSubmit", "--as", "worker")
	if err != nil || !strings.Contains(out, "1 unread in room local for worker") {
		t.Fatalf("hook --as worker: output %q, error %v", out, err)
	}

	send()
	t.Setenv("A2P2_NAME", "worker")
	hookInput(t, "")
	out, err = cli(t, "hook", "--harness", "claude", "--event", "UserPromptSubmit")
	if err != nil || !strings.Contains(out, "2 unread in room local for worker") {
		t.Fatalf("A2P2_NAME=worker hook: output %q, error %v", out, err)
	}

	send()
	t.Setenv("A2P2_NAME", "someone-else")
	hookInput(t, "")
	out, err = cli(t, "hook", "--harness", "claude", "--event", "UserPromptSubmit", "--as", "worker")
	if err != nil || !strings.Contains(out, "3 unread in room local for worker") {
		t.Fatalf("hook --as should override A2P2_NAME: output %q, error %v", out, err)
	}
}

// agy parses the output of every hook run as a JSON object.
func TestHookAnswersAgyWithAnObjectWhenThereIsNothingToSay(t *testing.T) {
	t.Setenv("A2P2_HOME", t.TempDir())
	for name, want := range map[string]string{"agy": "{}\n", "claude": "", "codex": ""} {
		out, err := cli(t, "hook", "--harness", name, "--event", "PreInvocation")
		if err != nil || out != want {
			t.Errorf("%s: %v: %q, want %q", name, err, out, want)
		}
	}
}
