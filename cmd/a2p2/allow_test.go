package main

// D98: a2p2 allow is the person's act, and what an agent may do without a
// terminal once it was given.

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

// given counts the permissions d holds and those open.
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

// Nothing is allowed, stopped or dismissed unless a person types yes at a
// terminal outside an agent's shell, and --person is no way round.
func TestAllowIsRefusedInAnAgentsShellAwayFromATerminalAndWithPerson(t *testing.T) {
	d := newDaemonForCLI(t)
	setup := []string{"setup", "--room", "team"}
	for _, args := range [][]string{setup, {"stop"}, {"dismiss"}} {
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

// What is shown before the yes: this computer's full id, the address, the
// room, the number of computers and the end; then the list, stop and
// dismiss.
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
	for _, w := range []string{st.Node, "0.0.0.0:7423", "team", "let in 1 computer", otherID, "Until 20", "Any program running as you"} {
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
	if out, _, err := d.run(t, false, "", "status"); err != nil || !strings.Contains(out, "ended") {
		t.Fatalf("status: %q %v", out, err)
	}
	d.brokenOut = true
	if _, _, err := d.run(t, true, "", "allow", "dismiss"); exitCode(err) != 1 {
		t.Errorf("dismiss with failed output: %v", err)
	}
	d.brokenOut = false
	if out, _, err := d.run(t, true, "", "allow", "dismiss"); err != nil || !strings.Contains(out, "a person stopped it") {
		t.Fatalf("dismiss: %q %v", out, err)
	}
	if st, _ := d.s.Status(context.Background()); len(st.Allowances) != 0 {
		t.Fatal("shown after it was dismissed")
	}
	for _, args := range [][]string{{"setup"}, {"setup", "--room", "team", "--join"}, {"setup", "--join", "--machine", otherID},
		{"setup", "--room", "team", "--from", otherID}, {"setup", "--room", "team", "--for", "soon"}, {"setup", "--room", "team", "--for", "99999999999999d"}, {"give"}} {
		if _, _, err := d.run(t, true, "yes\n", "allow", args...); !errors.Is(err, errUsage) {
			t.Errorf("a2p2 allow %v: %v", args, err)
		}
	}
	if _, shown, err := d.run(t, true, "yes\n", "allow", "setup", "--join"); err == nil || !strings.Contains(shown, st.Node) {
		t.Fatalf("a join without --from: %q %v", shown, err) // refused, but the other computer's command needs this id
	}
}

// An agent that is refused is told what is needed — a person at a
// terminal, running the command it names — and never the command that
// would let the agent decide it (a2p2 allow); nothing is decided.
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

// With the permission the same commands work for an agent: net on takes
// only the terms shown, and an invite is a member's whatever flags it was
// asked with. A person at a terminal still makes an ordinary one.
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

// Under a permission a2p2 join reads the invite from standard input only.
func TestAllowJoinTakesTheInviteFromStandardInputOnly(t *testing.T) {
	inShell(t, nil)
	d := newDaemonForCLISurface(t, nil, localapi.Info{Version: "t"}, func(r *node.Rooms, o *node.SurfaceOpts) {
		o.Joiner = node.NewJoiner(r, nil, node.JoinerOpts{Name: "m"}) // a dial would panic
	})
	if _, _, err := d.run(t, true, "yes\n", "allow", "setup", "--join", "--from", otherID); err != nil {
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

// A daemon of this API from before permissions has no allow calls: an
// agent's ordinary invite goes on as it did, and a refusal under an open
// permission does not.
func TestAllowMissingFromAnOlderDaemonIsNoPermission(t *testing.T) {
	if !notAllowed(&localapi.Error{Msg: "no such local API call", Code: node.ErrorInvalid, Unknown: true}) {
		t.Fatal("an older daemon's answer stops the ordinary command")
	}
	if notAllowed(&localapi.Error{Msg: "not covered", Code: node.ErrorNotAllowed}) {
		t.Fatal("a refusal under a permission goes on to the ordinary command")
	}
}
