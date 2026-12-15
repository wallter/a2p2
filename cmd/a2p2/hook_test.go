package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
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
	base := "/tmp"
	if runtime.GOOS == "windows" {
		base = os.TempDir()
	}
	dir, err := os.MkdirTemp(base, "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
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
		_ = json.NewEncoder(w).Encode(localapi.Unread{Agent: "codex-project", Count: 1})
	})}
	defer srv.Close()
	go srv.Serve(ln)
	hookInput(t, harness.WakePrompt)
	if out, err := cli(t, "hook", "--harness", "codex", "--event", "UserPromptSubmit"); err != nil || calls.Load() != 0 || out != "" {
		t.Fatalf("watcher prompt made %d requests, output %q, error %v", calls.Load(), out, err)
	}
	hookInput(t, "")
	out, err := cli(t, "hook", "--harness", "codex", "--event", "UserPromptSubmit")
	if err != nil || calls.Load() != 1 || !strings.Contains(out, "1 unread message") {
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
