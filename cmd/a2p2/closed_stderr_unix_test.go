//go:build unix

package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/surfacetest"
)

// A script that runs `a2p2 inbox --peek 2>&1 | grep -q TEXT` under pipefail saw
// exit 141 when grep closed the pipe between the messages and the hint.
func TestAReaderThatIsGoneBeforeTheHintDoesNotChangeTheExitCode(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(surfacetest.TempDir(t, "a2p2"), "state")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"name":"gone","ui":"127.0.0.1:0"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// run gives the command a pipe that nobody reads as stderr, or as both.
	run := func(both bool, args ...string) (string, error) {
		t.Helper()
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Close()
		defer func() { _ = w.Close() }()
		cmd := exec.Command(exe, args...)
		cmd.Env = append(os.Environ(), "A2P2_TEST_EXEC_MAIN=1", "A2P2_HOME="+home)
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, w
		if both {
			cmd.Stdout = w
		}
		err = cmd.Run()
		return out.String(), err
	}
	t.Cleanup(func() { _, _ = run(false, "stop") })

	if _, err := run(false, "send", "--as", "alice", "--to", "bob", "findme"); err != nil {
		t.Fatalf("send: %v", err)
	}
	if out, err := run(false, "inbox", "--as", "bob", "--peek"); err != nil || !strings.Contains(out, "findme") {
		t.Fatalf("peek: %v\n%s", err, out)
	}
	var exit *exec.ExitError
	if _, err := run(false, "no-such-command"); !errors.As(err, &exit) || exit.ExitCode() != 2 {
		t.Fatalf("a usage error: %v, want its own exit code 2", err)
	}
	if _, err := run(true, "inbox", "--as", "bob", "--peek"); !errors.As(err, &exit) || exit.ExitCode() != -1 {
		t.Fatalf("messages that nobody reads: %v, want the end by SIGPIPE as before", err)
	}
}
