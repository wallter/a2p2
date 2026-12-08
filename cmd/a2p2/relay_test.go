package main

// D95: a2p2 relay add and remove are the person's acts, like confirm:
// refused in an agent's shell and away from a terminal, with no --person
// way around; listing needs neither.

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestRelayAddIsRefusedWithoutATerminalAndInAnAgentsShell: nothing is
// reserved or released unless the person types yes at a terminal outside
// an agent's shell.
func TestRelayAddIsRefusedWithoutATerminalAndInAnAgentsShell(t *testing.T) {
	d := newDaemonForCLI(t)
	ctx := context.Background()
	reserved := func() int {
		t.Helper()
		rs, err := d.s.Relays(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return len(rs)
	}
	if _, _, err := d.run(t, false, "yes\n", "relay", "add", "slack"); !errors.Is(err, errNoTerminal) {
		t.Fatalf("away from a terminal: %v", err)
	}
	if _, _, err := d.run(t, false, "yes\n", "relay", "add", "slack", "--person"); err == nil {
		t.Fatal("--person reserved a relay away from a terminal")
	}
	inShell(t, map[string]string{"CLAUDECODE": "1"})
	if _, _, err := d.run(t, true, "yes\n", "relay", "add", "slack"); err == nil || !strings.Contains(err.Error(), "belongs to an agent") {
		t.Fatalf("in an agent's shell: %v", err)
	}
	if n := reserved(); n != 0 {
		t.Fatalf("%d relays reserved by refused calls", n)
	}
	inShell(t, nil)
	if _, _, err := d.run(t, true, "no\n", "relay", "add", "slack"); err == nil || reserved() != 0 {
		t.Fatalf("an answer other than yes: %v", err)
	}
	out, _, err := d.run(t, true, "yes\n", "relay", "add", "slack")
	if err != nil || !strings.Contains(out, "slack is your relay") || reserved() != 1 {
		t.Fatalf("at a terminal: %q %v", out, err)
	}
	if out, _, err := d.run(t, false, "", "relay", "list"); err != nil || !strings.HasPrefix(out, "slack  reserved ") {
		t.Fatalf("list away from a terminal: %q %v", out, err)
	}
	if _, _, err := d.run(t, false, "", "relay", "remove", "slack"); !errors.Is(err, errNoTerminal) || reserved() != 1 {
		t.Fatalf("remove away from a terminal: %v", err)
	}
	inShell(t, map[string]string{"CODEX_THREAD_ID": "x"})
	if _, _, err := d.run(t, true, "", "relay", "remove", "slack"); err == nil || reserved() != 1 {
		t.Fatalf("remove in an agent's shell: %v", err)
	}
	inShell(t, nil)
	if _, _, err := d.run(t, true, "", "relay", "remove", "slack"); err != nil || reserved() != 0 {
		t.Fatalf("remove at a terminal: %v", err)
	}
}
