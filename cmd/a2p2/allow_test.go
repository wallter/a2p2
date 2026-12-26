package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

var otherID = strings.Repeat("ab", 32)

func (d *daemonForCLI) given(t *testing.T) (all, open int) {
	t.Helper()
	vs, err := d.s.Allowances(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range vs {
		if v.Open() {
			open++
		}
	}
	return len(vs), open
}

func TestAllowIsRefusedInAnAgentsShellAwayFromATerminalAndWithPerson(t *testing.T) {
	d := newDaemonForCLI(t)
	setup := []string{"setup", "--room", "team"}
	for _, args := range [][]string{setup, {"stop"}} {
		inShell(t, nil)
		if _, _, err := d.run(t, false, "yes\n", "allow", args...); !errors.Is(err, errNoTerminal) {
			t.Fatalf("%v away from a terminal: %v", args, err)
		}
		for _, at := range []bool{true, false} {
			if _, _, err := d.run(t, at, "yes\n", "allow", append(args, "--person")...); !errors.Is(err, errUsage) {
				t.Fatalf("%v --person: %v", args, err)
			}
		}
		inShell(t, map[string]string{"CLAUDECODE": "1"})
		if _, _, err := d.run(t, true, "yes\n", "allow", args...); err == nil || !strings.Contains(err.Error(), "belongs to an agent") {
			t.Fatalf("%v in an agent's shell: %v", args, err)
		}
	}
	inShell(t, nil)
	if _, _, err := d.run(t, true, "no\n", "allow", setup...); err == nil {
		t.Fatal("allowed after an answer other than yes")
	}
	if all, _ := d.given(t); all != 0 {
		t.Fatalf("%d permissions given by refused calls", all)
	}
}

func TestAllowSetupShowsWhatItAllowsAndStopSaysWhatStays(t *testing.T) {
	inShell(t, nil)
	d := newDaemonForCLI(t)
	_, shown, err := d.run(t, true, "yes\n", "allow", "setup", "--room", "team", "--machine", otherID, "--for", "3d")
	if err != nil {
		t.Fatal(err)
	}
	st, err := d.s.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{st.Node, "0.0.0.0:7423", "team", "let in 1 computer", otherID, "Until ", "Any program running as you"} {
		if !strings.Contains(shown, w) {
			t.Errorf("shown before the yes, without %q:\n%s", w, shown)
		}
	}
	if len(st.Allowances) != 1 || st.Allowances[0].Expires.Sub(st.Allowances[0].Created).Round(time.Minute) != 3*24*time.Hour {
		t.Fatalf("given: %+v", st.Allowances)
	}
	if out, _, err := d.run(t, false, "", "allow", "list"); err != nil || !strings.Contains(out, "open until") || !strings.Contains(out, otherID) {
		t.Fatalf("list, as anyone: %q %v", out, err)
	}
	out, _, err := d.run(t, true, "", "allow", "stop")
	if err != nil || !strings.Contains(out, "a2p2 net off") || !strings.Contains(out, "a2p2 room remove") {
		t.Fatalf("stop: %q %v", out, err)
	}
	if _, open := d.given(t); open != 0 {
		t.Fatal("still open after stop")
	}
	if out, _, err := d.run(t, false, "", "status"); err != nil || strings.Contains(out, "permission") {
		t.Fatalf("status shows what the person stopped: %q %v", out, err)
	}
	for _, args := range [][]string{{"setup"}, {"setup", "--room", "team", "--join"}, {"setup", "--join", "--machine", otherID, "--machine", otherID}, {"setup", "--join", "--count", "2"},
		{"setup", "--room", "team", "--from", otherID}, {"stop", "a", "b"}, {"list", "a"}, {"setup", "--room", "team", "--for", "soon"}, {"setup", "--room", "team", "--for", "99999999999999d"}, {"give"}} {
		if _, _, err := d.run(t, true, "yes\n", "allow", args...); !errors.Is(err, errUsage) {
			t.Errorf("a2p2 allow %v: %v", args, err)
		}
	}
	if _, shown, err := d.run(t, true, "yes\n", "allow", "setup", "--join"); err == nil || !strings.Contains(shown, st.Node) {
		t.Fatalf("a join without --machine: %q %v", shown, err)
	}
}

func TestReadingTheListOfPermissionsMarksThemReadOnlyForAPerson(t *testing.T) {
	inShell(t, nil)
	d := newDaemonForCLI(t)
	ctx := t.Context()
	if _, _, err := d.run(t, true, "yes\n", "allow", "setup", "--room", "team"); err != nil {
		t.Fatal(err)
	}
	news := func() int {
		t.Helper()
		as, err := d.s.Alerts(ctx, 0)
		if err != nil {
			t.Fatal(err)
		}
		return len(as)
	}
	list := func(terminal bool, args ...string) error {
		_, _, err := d.run(t, terminal, "", "allow", append([]string{"list"}, args...)...)
		return err
	}
	if err := list(false); err != nil || news() != 1 {
		t.Fatalf("a script read it: %v, %d alerts", err, news())
	}
	if err := list(true); err != nil || news() != 1 {
		t.Fatalf("it went to a file: %v, %d alerts", err, news())
	}
	d.outTerm = true
	if err := list(true, "--json"); err != nil || news() != 1 {
		t.Fatalf("--json is for a program: %v, %d alerts", err, news())
	}
	d.brokenOut = true
	if err := list(true); exitCode(err) != 1 || news() != 1 {
		t.Fatalf("a list that was not printed: %v, %d alerts", err, news())
	}
	d.brokenOut = false
	if err := list(true); err != nil || news() != 0 {
		t.Fatalf("the person read it: %v, %d alerts", err, news())
	}
}

func TestStoppingAPermissionThatEndedMarksItRead(t *testing.T) {
	inShell(t, nil)
	d := newDaemonForCLI(t)
	if _, _, err := d.run(t, true, "yes\n", "allow", "setup", "--room", "team"); err != nil {
		t.Fatal(err)
	}
	st, err := d.s.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	id := st.Allowances[0].ID
	if _, err := d.st.SettleAllowances(t.Context(), time.Now, func(store.Allowance, time.Time) string { return store.EndedTime }); err != nil {
		t.Fatal(err)
	}
	if out, _, err := d.run(t, true, "", "allow", "stop", id); err != nil || !strings.Contains(out, store.EndedTime) {
		t.Fatalf("stop: %q %v", out, err)
	}
	if as, err := d.s.Alerts(t.Context(), 0); err != nil || len(as) != 0 {
		t.Fatalf("alerts: %+v %v", as, err)
	}
	if _, _, err := d.run(t, true, "", "allow", "stop", id); err == nil || !strings.Contains(err.Error(), "a2p2 allow list") {
		t.Fatalf("a second stop: %v", err)
	}
}

func TestAllowRefusedAgentIsNotShownTheCommand(t *testing.T) {
	inShell(t, map[string]string{"CLAUDECODE": "1"})
	d := newDaemonForCLI(t)
	for _, args := range [][]string{{"net", "on"}, {"net", "on", "--outbound-only"}, {"net", "off"}} {
		_, shown, err := d.run(t, false, "yes\n", args[0], args[1:]...)
		if err == nil || !strings.Contains(err.Error(), "only a person can do this, at a terminal") ||
			strings.Contains(err.Error(), "a2p2 allow") || strings.Contains(err.Error()+shown, "a2p2 allow") {
			t.Errorf("a2p2 %v: %v %q", args, err, shown)
		}
	}
	if n, err := d.s.Status(context.Background()); err != nil || n.Decided.Request != "" {
		t.Fatalf("decided: %+v %v", n.Decided, err)
	}
}

func TestAllowAgentCommandsWorkUnderThePermission(t *testing.T) {
	inShell(t, nil)
	d := newDaemonForCLISurface(t, nil, localapi.Info{Version: "t"}, func(_ *node.Rooms, o *node.SurfaceOpts) {
		o.Network = node.Network{State: node.NetworkOn}
		o.Addrs = func() []string { return []string{"192.0.2.1:7423"} }
	})
	ctx := context.Background()
	if _, _, err := d.run(t, true, "yes\n", "allow", "setup", "--room", "team"); err != nil {
		t.Fatal(err)
	}
	inShell(t, map[string]string{"CLAUDECODE": "1", "A2P2_NAME": "claude-lab"})
	if _, _, err := d.run(t, false, "", "net", "on", "0.0.0.0:9"); err == nil || !strings.Contains(err.Error(), "other networking terms") {
		t.Fatalf("net on another port: %v", err)
	}
	if _, _, err := d.run(t, false, "", "net", "off"); err == nil {
		t.Fatal("an agent turned networking off")
	}
	out, _, err := d.run(t, false, "", "invite", "team", "--admin", "--history")
	if err != nil || !strings.HasPrefix(out, "a2p2:") {
		t.Fatalf("invite: %q %v", out, err)
	}
	vs, err := d.s.Allowances(ctx)
	if err != nil || vs[0].Invites != 1 || vs[0].Label != "claude-lab" {
		t.Fatalf("record: %+v %v", vs, err)
	}
	if _, _, err := d.run(t, false, "", "invite", "team"); err == nil || !strings.Contains(err.Error(), "is open") {
		t.Fatalf("a second open invite: %v", err)
	}
	inShell(t, nil)
	if _, _, err := d.run(t, true, "", "invite", "team"); err != nil {
		t.Fatalf("the person's own invite: %v", err)
	}
	if vs, _ := d.s.Allowances(ctx); vs[0].Invites != 1 {
		t.Fatal("the person's invite was made under the permission")
	}
}

func TestAnAllowedCommandWithSeveralAgentsInTheFolderAsksForAName(t *testing.T) {
	inShell(t, nil)
	d := newDaemonForCLISurface(t, nil, localapi.Info{Version: "t"}, func(_ *node.Rooms, o *node.SurfaceOpts) {
		o.Network = node.Network{State: node.NetworkOn}
		o.Addrs = func() []string { return []string{"192.0.2.1:7423"} }
	})
	if _, _, err := d.run(t, true, "yes\n", "allow", "setup", "--room", "team"); err != nil {
		t.Fatal(err)
	}
	proj := t.TempDir()
	inShell(t, map[string]string{"CLAUDECODE": "1", "CLAUDE_PROJECT_DIR": proj})
	for _, label := range []string{"one", "two"} {
		if _, err := d.s.Register(t.Context(), "claude", label, proj); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := d.run(t, false, "", "invite", "team"); err == nil || !strings.Contains(err.Error(), "give --as LABEL") {
		t.Fatalf("invite: %v", err)
	}
}

func TestAllowJoinTakesTheInviteFromStandardInputOnly(t *testing.T) {
	inShell(t, nil)
	d := newDaemonForCLISurface(t, nil, localapi.Info{Version: "t"}, func(r *node.Rooms, o *node.SurfaceOpts) {
		o.Joiner = node.NewJoiner(r, nil, node.JoinerOpts{Name: "m"})
	})
	if _, _, err := d.run(t, true, "yes\n", "allow", "setup", "--join", "--machine", otherID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.s.CreateRoom(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	inShell(t, map[string]string{"CLAUDECODE": "1"})
	fp, _ := core.KeyFingerprint(strings.Repeat("cd", 32))
	tok, err := core.EncodeToken(core.Token{Secret: [core.TokenSecretBytes]byte{1}, Fingerprint: fp, Addrs: []string{"192.0.2.1:7423"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.run(t, false, "", "join", tok); !errors.Is(err, errUsage) || !strings.Contains(err.Error(), "standard input") ||
		strings.Contains(err.Error(), tok) {
		t.Fatalf("an argument: %v", err)
	}
	if _, _, err := d.run(t, false, tok+"\n", "join"); err == nil || !strings.Contains(err.Error(), "computer it does not name") {
		t.Fatalf("an invite of another admin: %v", err)
	}
	vs, err := d.s.Allowances(context.Background())
	if err != nil || vs[0].Kind != store.AllowJoin || vs[0].Refusals != 1 || !vs[0].Open() {
		t.Fatalf("record: %+v %v", vs, err)
	}
}

func TestOnlyAMissingPermissionSendsOnToTheOrdinaryCommand(t *testing.T) {
	t.Parallel()
	if !notAllowed(&localapi.Error{Msg: "no permission", Code: node.ErrorNoPermission}) {
		t.Fatal("no permission does not go on to the ordinary command")
	}
	for _, code := range []string{node.ErrorNotAllowed, node.ErrorVersion, node.ErrorInvalid} {
		if notAllowed(&localapi.Error{Msg: "refused", Code: code}) {
			t.Fatalf("a %s answer goes on to the ordinary command", code)
		}
	}
}
