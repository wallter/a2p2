package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/mailwait"
	"github.com/wallter/a2p2/internal/node"
)

func TestWaitTakesItsNameFromAnAgentsShellAsInboxDoes(t *testing.T) {
	env := map[string]string{}
	old := getenv
	getenv = func(k string) string { return env[k] }
	t.Cleanup(func() { getenv = old })
	d := newDaemonForCLI(t)
	if _, _, err := d.run(t, false, "", "wait", "--wait", "1"); !errors.Is(err, errUsage) {
		t.Fatalf("outside an agent's shell: %v", err)
	}
	env["CLAUDECODE"], env["CLAUDE_PROJECT_DIR"] = "1", "/work/proj"
	// The unnamed shell first: it would take over a name already used here.
	for _, c := range [][2]string{{"", "claude-proj"}, {"lead", "lead"}} {
		name, want := c[0], c[1]
		env["A2P2_NAME"] = name
		c := newCmd(t.Context(), "wait")
		var out, errOut bytes.Buffer
		c.cl, c.out, c.errOut, c.home = d.cl, &out, &errOut, d.home
		err := waitCmd(c, []string{"--wait", "1"})
		if !errors.Is(err, mailwait.ErrRanOut) || !strings.Contains(out.String(), "for "+want+" ") || strings.Count(errOut.String(), "acting as "+want+"@") != 1 {
			t.Fatalf("%q: %q %q %v", want, out.String(), errOut.String(), err)
		}
	}
	if _, _, err := d.run(t, false, "", "wait", "--as", "", "--wait", "1"); !errors.Is(err, errUsage) {
		t.Errorf("empty --as: %v", err)
	}
	if _, _, err := d.run(t, false, "", "wait", "--person", "--wait", "1"); errorCode(err) != node.ErrorNotAllowed {
		t.Errorf("--person: %v", err)
	}
}

func TestAWaitNeverListensSilentlyUnderANameNobodyUses(t *testing.T) {
	d := newDaemonForCLI(t)
	proj := t.TempDir()
	inShell(t, map[string]string{"CLAUDECODE": "1", "CLAUDE_PROJECT_DIR": proj})
	wait := func() (string, string, error) {
		c := newCmd(t.Context(), "wait")
		var out, errOut bytes.Buffer
		c.cl, c.out, c.errOut, c.home = d.cl, &out, &errOut, d.home
		err := waitCmd(c, []string{"--wait", "1"})
		return out.String(), errOut.String(), err
	}
	if _, said, err := wait(); !errors.Is(err, mailwait.ErrRanOut) || !strings.Contains(said, "no agent was in this folder") {
		t.Fatalf("a new name: %q %v", said, err)
	}
	if _, said, err := wait(); !errors.Is(err, mailwait.ErrRanOut) || strings.Contains(said, "no agent was in this folder") {
		t.Fatalf("a name in use: %q %v", said, err)
	}
	if _, err := d.s.Register(t.Context(), "claude", "lead", proj); err != nil {
		t.Fatal(err)
	}
	if _, _, err := wait(); err == nil || !strings.Contains(err.Error(), "give --as LABEL") || !strings.Contains(err.Error(), "lead") {
		t.Fatalf("two names: %v", err)
	}
}
