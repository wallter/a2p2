//go:build unix

package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/surfacetest"
)

func TestWatchProcessExitsCleanlyOnSIGHUPAndStopsAdapterOnSIGTERM(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	scratch := surfacetest.TempDir(t, "a2p2")
	home := filepath.Join(scratch, "state")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"name":"watch-sig","ui":"127.0.0.1:0"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "A2P2_TEST_EXEC_MAIN=1", "A2P2_HOME="+home)
	runCLI := func(args ...string) (string, string, error) {
		cmd := exec.Command(exe, args...)
		cmd.Env = env
		var out, errb bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errb
		err := cmd.Run()
		return out.String(), errb.String(), err
	}
	t.Cleanup(func() { _, _, _ = runCLI("stop") })

	if _, serr, err := runCLI("inbox", "--as", "reader", "--room", "local", "--peek"); err != nil {
		t.Fatalf("seed reader: %v (%s)", err, serr)
	}

	childPath := filepath.Join(scratch, "child")
	pidTmp := filepath.Join(scratch, "pid")
	adapter := filepath.Join(scratch, "slow-adapter")
	script := "#!/bin/sh\necho \"$$\" > \"" + pidTmp + "\" && mv \"" + pidTmp + "\" \"" + childPath + "\"\nexec sleep 10\n"
	if err := os.WriteFile(adapter, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	awaitListening := func() {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			out, _, err := runCLI("status", "--agent", "reader", "--listening")
			if err == nil && strings.Contains(out, "listener: open, a2p2 wait --watch since") {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("watcher never opened an inbox wait")
	}

	watch1 := exec.Command(exe, "wait", "--as", "reader", "--watch", "--notify-to", adapter, "--room", "local", "--first", "ready")
	watch1.Env = env
	var w1Err bytes.Buffer
	watch1.Stderr = &w1Err
	if err := watch1.Start(); err != nil {
		t.Fatal(err)
	}
	awaitListening()
	if err := watch1.Process.Signal(syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	if err := watch1.Wait(); err != nil {
		t.Fatalf("idle watcher on SIGHUP: %v (stderr=%q)", err, w1Err.String())
	}

	if _, serr, err := runCLI("send", "--as", "writer", "--room", "local", "--to", "reader", "ready to review"); err != nil {
		t.Fatalf("send ready: %v (%s)", err, serr)
	}

	watch2 := exec.Command(exe, "wait", "--as", "reader", "--watch", "--notify-to", adapter, "--room", "local", "--first", "ready")
	watch2.Env = env
	var w2Err bytes.Buffer
	watch2.Stderr = &w2Err
	if err := watch2.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(8 * time.Second)
	var childPID int
	for time.Now().Before(deadline) {
		b, err := os.ReadFile(childPath)
		if err == nil && len(bytes.TrimSpace(b)) > 0 {
			childPID, err = strconv.Atoi(strings.TrimSpace(string(b)))
			if err != nil {
				t.Fatalf("bad child pid %q: %v", b, err)
			}
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if childPID == 0 {
		_ = watch2.Process.Kill()
		_ = watch2.Wait()
		t.Fatalf("adapter never started (stderr=%q)", w2Err.String())
	}

	if err := watch2.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	waitErr := watch2.Wait()
	var ee *exec.ExitError
	if !errors.As(waitErr, &ee) || ee.ExitCode() != 2 {
		t.Fatalf("watcher on SIGTERM during adapter: got %v, want exit 2 (stderr=%q)", waitErr, w2Err.String())
	}
	if !strings.Contains(w2Err.String(), "prompt may already be queued") {
		t.Fatalf("expected uncertain-delivery hint on stderr, got %q", w2Err.String())
	}
	killDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(killDeadline) {
		if err := syscall.Kill(childPID, 0); errors.Is(err, syscall.ESRCH) {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err := syscall.Kill(childPID, 0); !errors.Is(err, syscall.ESRCH) {
		_ = syscall.Kill(childPID, syscall.SIGKILL)
		t.Fatalf("adapter child %d still alive after watcher SIGTERM", childPID)
	}

	out, serr, err := runCLI("wait", "--as", "reader", "--room", "local", "--first", "ready", "--wait", "2")
	if err != nil {
		t.Fatalf("mail should remain available after interrupted delivery: %v (%s)", err, serr)
	}
	if !strings.Contains(out, "ready to review") {
		t.Fatalf("expected ready message to remain unread, got %q", out)
	}
}
