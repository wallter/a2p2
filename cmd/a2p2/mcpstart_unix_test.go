//go:build unix

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/surfacetest"
)

// installedA2P2 is a command that says it is version and notes other calls.
func installedA2P2(t *testing.T, dir, version, status string) (path, ran string) {
	t.Helper()
	path, ran = filepath.Join(dir, "a2p2-"+version), filepath.Join(dir, "ran-"+version)
	script := "#!/bin/sh\nif [ \"$1\" = version ]; then echo '{\"version\":\"" + version + "\"}'; exit; fi\necho \"$A2P2_HOME $*\" >> '" + ran + "'\n" + status + "\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path, ran
}

func stoppedStarter(dir, command, last string) *daemonStarter {
	return &daemonStarter{cl: localapi.NewClient(filepath.Join(dir, "sock")), home: dir, command: command, last: last, turn: make(chan struct{}, 1)}
}

func TestAnMCPServerThatOutlivedAnUpgradeStartsTheInstalledVersion(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	older, ranOlder := installedA2P2(t, dir, "v1.0.0", "")
	newer, ranNewer := installedA2P2(t, dir, "v1.1.0", "")
	link := filepath.Join(dir, "a2p2")
	if err := os.Symlink(older, link); err != nil {
		t.Fatal(err)
	}
	s := stoppedStarter(dir, startedAs(link), "v1.0.0")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(newer, link); err != nil {
		t.Fatal(err)
	}
	if err := s.ensure(t.Context()); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(ranNewer); string(b) != dir+" status --fingerprint\n" {
		t.Fatalf("the new version ran %q", b)
	}
	if _, err := os.Stat(ranOlder); err == nil {
		t.Fatal("the old version ran")
	}
}

func TestAToolCallDoesNotStartADaemonOlderThanTheOneItLastSaw(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	older, ran := installedA2P2(t, dir, "v1.0.0", "")
	err := stoppedStarter(dir, older, "v1.1.0").ensure(t.Context())
	if err == nil || !strings.Contains(err.Error(), "v1.1.0") || !strings.Contains(err.Error(), older) {
		t.Fatal(err)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Fatal("it started the older daemon")
	}
}

func TestAToolCallSaysWhyTheInstalledA2P2CouldNotStartTheDaemon(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	command, _ := installedA2P2(t, dir, "v1.0.0", "echo 'a2p2: the disk is full' >&2; exit 1")
	if err := stoppedStarter(dir, command, "").ensure(t.Context()); err == nil || !strings.HasSuffix(err.Error(), "could not start it: the disk is full") {
		t.Fatal(err)
	}
}

func TestACancelledToolCallDoesNotWaitForTheStartOfAnother(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	command, ran := installedA2P2(t, dir, "v1.0.0", "")
	s := stoppedStarter(dir, command, "")
	s.turn <- struct{}{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.ensure(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Fatal("the cancelled call started a daemon")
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
