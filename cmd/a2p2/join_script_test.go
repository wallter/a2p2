package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
)

func (d *daemonForCLI) inviteFor(t *testing.T, room string, flags ...string) string {
	t.Helper()
	out, serr, err := d.run(t, true, "yes\n", "invite", append([]string{room}, flags...)...)
	if err != nil {
		t.Fatalf("invite: %q %v", serr, err)
	}
	return strings.TrimSpace(out)
}

func TestAServerJoinsByAScriptAndGetsNoRemoteRights(t *testing.T) {
	inShell(t, nil)
	a, bot := wholeDaemon(t), wholeDaemon(t)
	token := a.inviteFor(t, "incidents")

	if _, _, err := bot.run(t, false, token+"\n", "join", "--no-wait"); err == nil || bot.network(t) != node.NetworkOff {
		t.Fatalf("without --person: %v, network %s", err, bot.network(t))
	}
	_, _, err := bot.run(t, false, "", "join", "--person", "--no-wait", token)
	if !errors.Is(err, errUsage) || !strings.Contains(err.Error(), "standard input") || strings.Contains(err.Error(), token) {
		t.Fatalf("the invite as an argument: %v", err)
	}
	out, serr, err := bot.run(t, false, token+"\n", "join", "--person", "--no-wait")
	if err != nil || strings.Contains(serr, "Type yes") || strings.Contains(out+serr, token) || bot.network(t) != node.NetworkOutbound {
		t.Fatalf("join: %q %q %v, network %s", out, serr, err, bot.network(t))
	}
	u := callOf[localapi.Status](t, bot, "status", localapi.Empty{}).Unattended
	if u == nil || u.Count != 1 || u.Command != "join" {
		t.Fatalf("not counted: %+v", u)
	}
	if bot.hasRoom(t, "incidents") {
		t.Fatal("joined before the admin's person approved")
	}
	if _, serr, err := a.run(t, true, "yes\n", "confirm"); err != nil {
		t.Fatalf("confirm: %q %v", serr, err)
	}
	surfacetest.Eventually(t, 20*time.Second, "the room", func() bool { return bot.hasRoom(t, "incidents") })

	// A restarted container runs its start script again.
	if out, _, err := bot.run(t, false, token+"\n", "join", "--person"); err != nil || !strings.Contains(out, "joined room") {
		t.Fatalf("again: %q %v", out, err)
	}
	if out, _, err := bot.run(t, false, token+"\n", "join", "--person", "--json"); err != nil || !strings.Contains(out, `"state":"signed"`) {
		t.Fatalf("again, as JSON: %q %v", out, err)
	}

	st := callOf[localapi.Status](t, a, "status", localapi.Empty{})
	if len(st.Permissions) != 0 {
		t.Fatalf("the join gave permissions: %+v", st.Permissions)
	}
	for _, op := range []struct{ name, args string }{{"status", `{}`}, {"sessions", `{}`}, {"send", `{"room":"incidents","text":"x"}`},
		{"prompts", `{}`}, {"answer", `{"id":"x","verdict":"once"}`}, {"answer", `{"id":"x","verdict":"deny"}`}} {
		req := localapi.RemoteAskReq{Computer: st.Node, Op: op.name, Args: json.RawMessage(op.args), Key: "k"}
		if err := bot.cl.Call(t.Context(), "remote/ask", req, nil); localapi.RefusalOf(err).Code != node.ErrorNotAllowed {
			t.Errorf("the bot asks %s: %v", op.name, err)
		}
	}
}

func TestAScriptedJoinIsRefusedInAnAgentsShellAndForAnAdmin(t *testing.T) {
	a, bot := wholeDaemon(t), wholeDaemon(t)
	inShell(t, map[string]string{"CLAUDECODE": "1"})
	for _, at := range []bool{true, false} {
		if _, _, err := bot.run(t, at, someInvite(t)+"\n", "join", "--person"); err == nil || !strings.Contains(err.Error(), "belongs to an agent") {
			t.Fatalf("in an agent's shell, terminal %v: %v", at, err)
		}
	}
	inShell(t, nil)
	token := a.inviteFor(t, "incidents", "--admin")
	if _, _, err := bot.run(t, false, token+"\n", "join", "--person"); err == nil || !strings.Contains(err.Error(), "admin of the room") {
		t.Fatalf("an invite for an admin: %v", err)
	}
	st := callOf[localapi.Status](t, bot, "status", localapi.Empty{})
	if st.Network.State != node.NetworkOff || len(st.Joining) != 0 || st.Unattended != nil {
		t.Fatalf("something changed: %+v", st)
	}
}

func TestStatusAndDoctorSayWhyAScriptedJoinWasRefused(t *testing.T) {
	inShell(t, nil)
	a, bot := wholeDaemon(t), wholeDaemon(t)
	token := a.inviteFor(t, "incidents")
	if _, serr, err := bot.run(t, false, token+"\n", "join", "--person", "--no-wait"); err != nil {
		t.Fatalf("join: %q %v", serr, err)
	}
	if _, serr, err := a.run(t, true, "yes\n", "confirm", "--decline"); err != nil {
		t.Fatalf("decline: %q %v", serr, err)
	}
	const why = "the person on the admin machine declined the request"
	surfacetest.Eventually(t, 20*time.Second, "the reason in status", func() bool {
		out, _, err := bot.run(t, false, "", "status")
		return err == nil && strings.Contains(out, "could not join incidents: "+why) && !strings.Contains(out, "waiting to join")
	})
	if out, _, _ := bot.run(t, false, "", "doctor"); !strings.Contains(out, why) {
		t.Errorf("doctor: %s", out)
	}
	if _, _, err := bot.run(t, false, token+"\n", "join", "--person"); exitStatus(err) != 1 || !strings.Contains(err.Error(), why) {
		t.Errorf("the used invite again: %v", err)
	}
	if _, serr, err := bot.run(t, false, a.inviteFor(t, "incidents")+"\n", "join", "--person", "--no-wait"); err != nil {
		t.Fatalf("a new invite: %q %v", serr, err)
	}
	if out, _, _ := bot.run(t, false, "", "status"); strings.Contains(out, why) || !strings.Contains(out, "waiting to join incidents") {
		t.Errorf("after a new invite: %s", out)
	}
}
