package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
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
		if err := harness.HookWith(t.Context(), d.cl, "claude", "UserPromptSubmit", "", "", in, &out); err != nil {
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

func TestOnlyTheFirstReadingCommandWithAsNamesTheSession(t *testing.T) {
	d, _, _ := claudeSession(t)
	isNow := func(want string) {
		t.Helper()
		if out, _, err := d.run(t, false, "", "whoami"); err != nil || !strings.Contains(out, "agent    "+want) {
			t.Fatalf("%q %v, want %s", out, err, want)
		}
	}
	for _, args := range [][]string{{"send", "--as", "x", "hi"}, {"inbox", "--as", "x", "--peek"}, {"history", "--as", "x"}} {
		if _, said, err := d.run(t, false, "", args[0], args[1:]...); err != nil || strings.Contains(said, "this session") {
			t.Fatalf("%v: %q %v", args, said, err)
		}
		isNow("claude-")
	}
	if _, said, err := d.run(t, false, "", "inbox", "--as", "lead"); err != nil || strings.Count(said, "this session is now lead") != 1 {
		t.Fatalf("%q %v", said, err)
	}
	isNow("lead@")
	if _, said, err := d.run(t, false, "", "inbox", "--as", "helper"); err != nil || strings.Contains(said, "this session") {
		t.Fatalf("a sub-agent: %q %v", said, err)
	}
	isNow("lead@")
}

func TestReadingAsAnAgentOfAnotherHarnessDoesNotRenameTheSession(t *testing.T) {
	d, _, _ := claudeSession(t)
	if _, err := d.s.Register(t.Context(), "codex", "worker", "/work"); err != nil {
		t.Fatal(err)
	}
	if _, said, err := d.run(t, false, "", "inbox", "--as", "worker"); err != nil || strings.Contains(said, "this session") {
		t.Fatalf("%q %v", said, err)
	}
	if as, err := d.s.AgentsFor(t.Context(), "codex", "worker", "/work", false); err != nil || len(as) != 1 {
		t.Fatalf("it left its harness: %+v %v", as, err)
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
		Session: localapi.Session{ID: "claude:s1"}, Name: node.NameSet}, nil); err == nil {
		t.Error("a session took the person's name")
	}
}
