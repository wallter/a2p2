//go:build unix

package main

import (
	"bufio"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/surfacetest"
)

func TestACommandIsNamedByTheLinkItWasStartedBy(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	old, link := filepath.Join(dir, "a2p2-v1"), filepath.Join(dir, "a2p2")
	if err := os.WriteFile(old, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(old, link); err != nil {
		t.Fatal(err)
	}
	if got := startedAs(link); got != link {
		t.Fatalf("%q, want the link %q: it is moved to the next version", got, link)
	}
}

func TestAToolCallInARunningSessionStartsAStoppedDaemonAndKeepsStdoutForTheProtocol(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	home := surfacetest.TempDir(t, "a2p2")
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"name":"m","ui":"127.0.0.1:0"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(home, 0o700); err != nil {
		t.Fatal(err)
	}
	command := func(args ...string) *exec.Cmd {
		c := exec.Command(exe, args...)
		c.Env = append(os.Environ(), "A2P2_TEST_EXEC_MAIN=1", "A2P2_HOME="+home)
		return c
	}
	stop := func() {
		if out, err := command("stop").CombinedOutput(); err != nil {
			t.Errorf("stop: %v %s", err, out)
		}
	}
	t.Cleanup(stop)
	server := command("mcp", "--harness", "test")
	in, _ := server.StdinPipe()
	out, _ := server.StdoutPipe()
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(); _ = server.Wait() })
	lines := make(chan string, 10)
	go func() {
		defer close(lines)
		for sc := bufio.NewScanner(out); sc.Scan(); {
			lines <- sc.Text()
		}
	}()
	ask := func(request string) string {
		t.Helper()
		if _, err := in.Write([]byte(request + "\n")); err != nil {
			t.Fatal(err)
		}
		select {
		case l := <-lines:
			var reply struct {
				Result json.RawMessage `json:"result"`
			}
			if err := json.Unmarshal([]byte(l), &reply); err != nil || reply.Result == nil {
				t.Fatalf("not a protocol answer on stdout: %q", l)
			}
			return l
		case <-time.After(20 * time.Second):
			t.Fatal("no answer")
		}
		return ""
	}
	ask(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`)
	if _, err := in.Write([]byte(`{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	stop()
	if _, up := daemon.Running(t.Context(), home); up {
		t.Fatal("the daemon still runs")
	}
	if l := ask(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"inbox","arguments":{}}}`); strings.Contains(l, `"isError":true`) {
		t.Fatal(l)
	}
	if _, up := daemon.Running(t.Context(), home); !up {
		t.Fatal("the tool call did not start the daemon")
	}
}
