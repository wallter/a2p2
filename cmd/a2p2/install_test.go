package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/harness"
)

func TestAFailedInstallWithJSONHasAnErrorField(t *testing.T) {
	old := executablePath
	executablePath = func() (string, error) { return "/opt/bin/a2p2", nil }
	t.Cleanup(func() { executablePath = old })
	var out strings.Builder
	c := newCmd(context.Background(), "install")
	c.out = &out
	err := runInstall(c, "install", []string{"claude", "--json"}, func(string, harness.Options) (string, error) {
		return "did a part", errors.New("hook write failed")
	})
	var got installReport
	if uerr := json.Unmarshal([]byte(out.String()), &got); uerr != nil {
		t.Fatalf("%q: %v", out.String(), uerr)
	}
	if got.Report != "did a part" || got.Error != "hook write failed" || got.Code == "" {
		t.Errorf("json %+v", got)
	}
	if !errors.As(err, new(reported)) || exitStatus(err) == 0 {
		t.Errorf("err %T %v", err, err)
	}
}

func TestTheLinesOfAHarnessProgramStayLines(t *testing.T) {
	err := harness.Lines(errors.New("claude mcp add failed: one\r\ntwo \x1b[31m"))
	got := errorText(err)
	want := "claude mcp add failed: one\n  two " + `\u{1b}[31m`
	if got != want {
		t.Errorf("%q, want %q", got, want)
	}
	if got := errorText(errors.New("a\nb")); strings.Contains(got, "\n") {
		t.Errorf("any other text keeps one line: %q", got)
	}
}

// uninstallHome is a running daemon beside a HOME with a hook of a2p2 in it
// and no install record, and the program that would be deleted.
func uninstallHome(t *testing.T) (d *daemonForCLI, hooks, program string) {
	t.Helper()
	d = wholeDaemon(t)
	user := t.TempDir()
	for _, v := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "XDG_CONFIG_HOME", "HERMES_HOME", "PI_CODING_AGENT_DIR"} {
		t.Setenv(v, "")
	}
	t.Setenv("HOME", user)
	t.Setenv("A2P2_HOME", d.home)
	t.Setenv("PATH", t.TempDir())
	program = filepath.Join(user, "a2p2")
	hooks = filepath.Join(user, ".claude", "settings.json")
	body := `{"hooks":{"UserPromptSubmit":[{"hooks":[{"type":"command","command":"` + program + ` hook --harness claude --event UserPromptSubmit"}]}]}}`
	if err := os.MkdirAll(filepath.Dir(hooks), 0o700); err != nil {
		t.Fatal(err)
	}
	for path, text := range map[string]string{hooks: body, program: "x"} {
		if err := os.WriteFile(path, []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	old := executablePath
	executablePath = func() (string, error) { return program, nil }
	t.Cleanup(func() { executablePath = old })
	return d, hooks, program
}

func uninstallAllRun(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out strings.Builder
	c := newCmd(context.Background(), "uninstall")
	c.out = &out
	err := runInstall(c, "uninstall", args, harness.Uninstall)
	return out.String(), err
}

func running(t *testing.T, home string) bool {
	t.Helper()
	_, ok := daemon.Running(t.Context(), home)
	return ok
}

func TestUninstallAllStopsTheDaemonAndNamesWhatStaysWithoutDeletingIt(t *testing.T) {
	d, hooks, program := uninstallHome(t)
	out, err := uninstallAllRun(t, "--all", "--dry-run")
	if err != nil || !strings.Contains(out, "would stop the daemon") || !strings.Contains(out, "Nothing was changed") {
		t.Fatalf("dry run: %v\n%s", err, out)
	}
	if !running(t, d.home) {
		t.Fatal("the dry run stopped the daemon")
	}
	out, err = uninstallAllRun(t, "--all")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, part := range []string{"claude:\n", "stopped the daemon", "  " + program, "  " + d.home, "deletes neither"} {
		if !strings.Contains(out, part) {
			t.Errorf("no %q in\n%s", part, out)
		}
	}
	if running(t, d.home) {
		t.Error("the daemon runs")
	}
	if b, _ := os.ReadFile(hooks); strings.Contains(string(b), "a2p2") {
		t.Errorf("%s", b)
	}
	for _, path := range []string{program, d.home} {
		if _, err := os.Stat(path); err != nil {
			t.Error(err)
		}
	}
}

// A daemon of another version, or one that hangs, refuses the look and has the home all the same.
func TestUninstallAllFailsWhenADaemonThatDoesNotAnswerStays(t *testing.T) {
	d, _, program := uninstallHome(t)
	link := daemon.SockPath(d.home)
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	old, oldRetry := stopWait, stopRetry
	stopWait, stopRetry = 50*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { stopWait, stopRetry = old, oldRetry })
	if out, err := uninstallAllRun(t, "--all", "--dry-run"); err != nil || !strings.Contains(out, "would stop the daemon") {
		t.Errorf("dry run: %v\n%s", err, out)
	}
	out, err := uninstallAllRun(t, "--all")
	if err == nil || !strings.Contains(out, "the daemon did not stop") || strings.Contains(out, "no daemon is running") || strings.Contains(out, "  "+program+"\n") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestUninstallAllThatFailsNamesNothingToDelete(t *testing.T) {
	_, hooks, program := uninstallHome(t)
	if err := os.WriteFile(hooks, []byte(`{"a2p2": broken`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := uninstallAllRun(t, "--all", "--json")
	var got installReport
	if uerr := json.Unmarshal([]byte(out), &got); uerr != nil {
		t.Fatalf("%q: %v", out, uerr)
	}
	if err == nil || !strings.Contains(got.Error, "claude") || len(got.Delete) != 0 || strings.Contains(got.Report, program+"\n") {
		t.Errorf("%v %+v", err, got)
	}
}

func TestUninstallTakesAHarnessOrAll(t *testing.T) {
	for _, args := range [][]string{{}, {"claude", "--all"}} {
		if _, err := uninstallAllRun(t, args...); !errors.Is(err, errUsage) {
			t.Errorf("%v: %v", args, err)
		}
	}
	c := newCmd(context.Background(), "install")
	if err := runInstall(c, "install", []string{"--all"}, harness.Install); !errors.Is(err, errUsage) {
		t.Errorf("install --all: %v", err)
	}
}
