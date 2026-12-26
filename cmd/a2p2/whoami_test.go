package main

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/mailwait"
	"github.com/wallter/a2p2/internal/node"
)

// claudeSession is a session whose MCP server has just started in a folder.
func claudeSession(t *testing.T) (d *daemonForCLI, env map[string]string, hook func() string) {
	t.Helper()
	dir := t.TempDir()
	env = map[string]string{"CLAUDECODE": "1", "CLAUDE_PROJECT_DIR": dir, "CLAUDE_CODE_SESSION_ID": "s1", "CLAUDE_PID": "7"}
	inShell(t, env)
	t.Setenv("CLAUDE_PROJECT_DIR", dir)
	t.Setenv("CLAUDE_PID", "7")
	d = newDaemonForCLI(t)
	server := localapi.RegisterReq{Harness: "claude", Cwd: dir, Session: localapi.Session{ID: "claude:s1", Process: "claude:7"}}
	if err := d.cl.Call(t.Context(), "register", server, nil); err != nil {
		t.Fatal(err)
	}
	return d, env, func() string {
		t.Helper()
		var out bytes.Buffer
		in := strings.NewReader(`{"session_id":"` + env["CLAUDE_CODE_SESSION_ID"] + `","cwd":"/"}`)
		if err := harness.RunHook(t.Context(), harness.HookRun{Harness: "claude", Event: "UserPromptSubmit", Home: filepath.Dir(d.sock), Stdin: in, Stdout: &out}); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
}

func TestWhoamiNameNamesTheSessionForShellAndHook(t *testing.T) {
	d, env, hook := claudeSession(t)
	out, said, err := d.run(t, false, "", "whoami", "--name", "lead")
	if err != nil || !strings.Contains(out, "agent    lead@") || !strings.Contains(said, "this session is now lead") {
		t.Fatalf("%q %q %v", out, said, err)
	}
	if out, _, err := d.run(t, false, "", "whoami"); err != nil || !strings.Contains(out, "agent    lead@") {
		t.Fatalf("a later command: %q %v", out, err)
	}
	if _, _, err := d.run(t, false, "", "send", "--as", "bob", "--to", "lead", "zq secret"); err != nil {
		t.Fatal(err)
	}
	if got := hook(); !strings.Contains(got, "1 unread in room local for lead: call inbox") || strings.Contains(got, "zq") {
		t.Fatalf("the hook: %s", got)
	}
	if st, err := d.cl.BriefStatus(t.Context()); err != nil {
		t.Fatal(err)
	} else if out, _, _ := d.run(t, false, "", "status"); strings.Contains(out, "claude-") {
		t.Fatalf("the automatic name is left: %s %+v", out, st)
	}
	env["A2P2_NAME"] = "fixed"
	if _, _, err := d.run(t, false, "", "whoami", "--name", "other"); err == nil || !strings.Contains(err.Error(), "A2P2_NAME=fixed") {
		t.Fatalf("a name from the start: %v", err)
	}
	if out, _, err := d.run(t, false, "", "whoami"); err != nil || !strings.Contains(out, "agent    fixed@") {
		t.Fatalf("A2P2_NAME wins: %q %v", out, err)
	}
}

// A sub-agent runs its commands in the session of its parent.
func TestNoCommandWithAsNamesTheSession(t *testing.T) {
	d, env, _ := claudeSession(t)
	isNow := func(want string) {
		t.Helper()
		if out, _, err := d.run(t, false, "", "whoami"); err != nil || !strings.Contains(out, "agent    "+want) {
			t.Fatalf("%q %v, want %s", out, err, want)
		}
	}
	const hint = "can give its MCP tools and hooks this name too: a2p2 whoami --name "
	for _, c := range []struct {
		args string
		said bool
	}{
		{"send --as x hi", false}, {"inbox --as x --peek", false}, {"history --as x", false},
		{"inbox --as x", true}, {"inbox --as x", false}, {"wait --as x --wait 1", false}, {"wait --as y --wait 1", true},
	} {
		args := strings.Fields(c.args)
		if _, said, err := d.run(t, false, "", args[0], args[1:]...); err != nil && !errors.Is(err, mailwait.ErrRanOut) || strings.Contains(said, hint) != c.said {
			t.Fatalf("%v: %q %v", args, said, err)
		}
		isNow("claude-")
	}
	if _, _, err := d.run(t, false, "", "whoami", "--name", "lead"); err != nil {
		t.Fatal(err)
	}
	if _, said, err := d.run(t, false, "", "inbox", "--as", "z"); err != nil || strings.Contains(said, hint) {
		t.Fatalf("the session has a name: %q %v", said, err)
	}
	isNow("lead@")
	env["CLAUDE_CODE_SESSION_ID"], env["CLAUDE_PID"] = "s2", "8"
	if _, said, err := d.run(t, false, "", "whoami", "--name", "lead"); err != nil || !strings.Contains(said, "another session used the name lead under 1m ago") {
		t.Fatalf("%q %v", said, err)
	}
}

func TestAShellInsideTwoHarnessesMustSayWhoItIs(t *testing.T) {
	d, env, _ := claudeSession(t)
	env["AI_AGENT"] = "claude-code"
	if _, _, err := d.run(t, false, "", "inbox"); err != nil {
		t.Fatalf("one harness: %v", err)
	}
	if _, _, err := d.run(t, false, "", "send", "--as", "bob", "--to", "lead", "for the lead"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.run(t, false, "", "whoami", "--name", "lead"); err != nil {
		t.Fatal(err)
	}
	env["CODEX_THREAD_ID"], env["CODEX_SESSION_ID"] = "c1", "c1" // what Codex adds to Claude Code's
	for _, args := range [][]string{{"inbox"}, {"wait", "--wait", "1"}, {"whoami"}, {"whoami", "--name", "x"}, {"send", "hi"}} {
		_, _, err := d.run(t, false, "", args[0], args[1:]...)
		if err == nil || !strings.Contains(err.Error(), "claude and codex") || !strings.Contains(err.Error(), "Add --as NAME") {
			t.Errorf("%v: %v", args, err)
		}
	}
	if out, _, err := d.run(t, false, "", "inbox", "--as", "reviewer"); err != nil || strings.Contains(out, "for the lead") {
		t.Errorf("the fix it names: %q %v", out, err)
	}
	env["A2P2_NAME"] = "reviewer"
	if out, _, err := d.run(t, false, "", "whoami"); err != nil || !strings.Contains(out, "agent    reviewer@") {
		t.Errorf("a name from the start: %q %v", out, err)
	}
	delete(env, "CODEX_THREAD_ID")
	delete(env, "CODEX_SESSION_ID")
	delete(env, "A2P2_NAME")
	if out, _, err := d.run(t, false, "", "inbox"); err != nil || !strings.Contains(out, "for the lead") {
		t.Errorf("the lead lost its mail: %q %v", out, err)
	}
}

func TestWhoamiNameWithoutAKnownSessionSaysWhatToDo(t *testing.T) {
	d := newDaemonForCLI(t)
	for want, env := range map[string]map[string]string{
		"give --as LABEL":     {},
		"the MCP tool whoami": {"OPENCODE": "1"},
	} {
		inShell(t, env)
		if _, _, err := d.run(t, true, "", "whoami", "--name", "lead"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v", env, err)
		}
	}
	if err := d.cl.Call(t.Context(), "register", localapi.RegisterReq{Harness: "claude", Label: node.HumanLabel, Shell: true,
		Session: localapi.Session{ID: "claude:s1"}, NameSession: true}, nil); err == nil {
		t.Error("a session took the person's name")
	}
}
