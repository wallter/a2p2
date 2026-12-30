package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWaitOutOfRangeIsReportedInTheFlagsTerms(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	for name, fn := range map[string]func(*cmd, []string) error{"doctor": doctor, "fetch": fetch} {
		c := newCmd(context.Background(), name)
		c.fs.SetOutput(io.Discard)
		c.cl = d.cl
		args := []string{"--wait", "121"}
		if name == "fetch" {
			args = append(args, "--as", "w", strings.Repeat("a", 64))
		}
		if err := fn(c, args); err == nil || !strings.Contains(err.Error(), "--wait takes 0 to 120 seconds") {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestNegativeCountsNameTheFlagTyped(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	if _, _, err := d.run(t, false, "", "inbox", "--as", "w", "--limit", "-3"); err == nil || !strings.Contains(err.Error(), "--limit must not be negative") {
		t.Fatalf("inbox --limit: %v", err)
	}
	if _, _, err := d.run(t, false, "", "history", "--as", "w", "-n", "-3"); err == nil || !strings.Contains(err.Error(), "-n must not be negative") {
		t.Fatalf("history -n: %v", err)
	}
}

func TestAgentShellNoticeNamesTheLabelActuallyUsedAndOnlyWithoutAs(t *testing.T) {
	d := newDaemonForCLI(t)
	dir := filepath.Join(t.TempDir(), "agent-proj")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	inShell(t, map[string]string{"CLAUDECODE": "1", "AI_AGENT": "claude-code/2", "CLAUDE_PROJECT_DIR": dir})
	for _, args := range [][]string{
		{"send", "--as", "tester", "--room", "team", "hello"},
		{"inbox", "--as", "tester", "--peek", "--room", "team"},
		{"history", "--as", "tester", "--room", "team"},
	} {
		if _, serr, err := d.run(t, false, "", args[0], args[1:]...); err != nil || strings.Contains(serr, "acting as") {
			t.Fatalf("%v: %q %v", args, serr, err)
		}
	}
	if _, serr, err := d.run(t, false, "", "send", "--person", "--room", "team", "by the person"); err == nil || strings.Contains(serr, "acting as") {
		t.Fatalf("rejected --person: %q %v", serr, err)
	}
	_, serr, err := d.run(t, false, "", "inbox", "--peek", "--room", "team")
	if err != nil || !strings.Contains(serr, "acting as claude-agent-proj@") || strings.Contains(serr, "tester") {
		t.Fatalf("inbox with neither flag: %q %v", serr, err)
	}
}
