package main

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/harness"
)

func (d *daemonForCLI) wakeHookOf(t *testing.T, name, agent string, call harness.WakeCall) (lines *bufio.Scanner, home string, done chan error) {
	t.Helper()
	c := newCmd(t.Context(), "hook")
	c.home = t.TempDir()
	c.pace = waitPace{retry: 5 * time.Millisecond, retryCap: 20 * time.Millisecond}
	r, w := io.Pipe()
	c.out = w
	done = make(chan error, 1)
	go func() { done <- c.hookWake(d.cl, name, agent, call); w.Close() }()
	return bufio.NewScanner(r), c.home, done
}

func quiet(t *testing.T, done chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the hook still waits")
	}
}

func TestThePluginsHookStaysAndPrintsOneFixedLineAWakeUntilTheSettingTurnsItOff(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	reader, writer := d.wakeAgent(t, "reader"), d.wakeAgent(t, "writer")
	lines, home, done := d.wakeHookOf(t, "hermes", reader, harness.WakeCall{})
	for range 2 {
		d.listening(t, "reader")
		d.mail(t, writer, reader)
		if !lines.Scan() || lines.Text() != harness.WakePrompt {
			t.Fatalf("line %q", lines.Text())
		}
	}
	d.listening(t, "reader")
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"wake":"off"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	d.mail(t, writer, reader)
	if lines.Scan() {
		t.Fatalf("turned off: %q", lines.Text())
	}
	quiet(t, done)
}

func TestTheCodexHookQueuesTheFixedPromptForItsOwnSessionOnceAndEnds(t *testing.T) {
	bin := t.TempDir()
	log := filepath.Join(bin, "log")
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" >> '"+log+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	d := newDaemonForCLI(t)
	reader, writer := d.wakeAgent(t, "reader"), d.wakeAgent(t, "writer")
	d.mail(t, writer, reader)
	_, _, done := d.wakeHookOf(t, "codex", reader, harness.WakeCall{Session: "s-1", Mode: "bypassPermissions"})
	quiet(t, done)
	if b, _ := os.ReadFile(log); len(b) != 0 {
		t.Fatalf("a session without approvals was woken: %s", b)
	}
	d.mail(t, writer, reader)
	_, _, done = d.wakeHookOf(t, "codex", reader, harness.WakeCall{Session: "s-1", Mode: "default"})
	quiet(t, done)
	if b, _ := os.ReadFile(log); string(b) != "queue\n--thread=s-1\n--message="+harness.WakePrompt+"\n" {
		t.Fatalf("codex ran with %q", b)
	}
}
