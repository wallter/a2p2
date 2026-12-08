package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// outboundDaemon is a test daemon whose machine only dials out; the
// package variable is reset as soon as it is built.
func outboundDaemon(t *testing.T) *daemonForCLI {
	t.Helper()
	cliHome(t)
	cliTestNetwork = node.Network{State: node.NetworkOutbound}
	defer func() { cliTestNetwork = node.Network{} }()
	return newDaemonForCLIWith(t, nil)
}

// A machine that only dials out cannot issue an invite, and the CLI says
// where to issue it instead; the refusal keeps its stable code.
func TestAnOutboundOnlyMachineCannotInviteAndIsToldToUseTheHubThroughTheCLI(t *testing.T) {
	d := outboundDaemon(t)
	_, serr, err := d.run(t, true, "", "room", "invite", "team")
	if err == nil || !strings.Contains(err.Error()+serr, node.InviteOutboundText) {
		t.Fatalf("invite: %q %v", serr, err)
	}
	if r := localapi.RefusalOf(err); r.Code != node.ErrorNetworkingOff {
		t.Fatalf("invite refusal code: %+v", r)
	}
}

func TestARoomCreatedOnAnOutboundOnlyMachineSaysNoOneCanJoinYetThroughTheCLI(t *testing.T) {
	d := outboundDaemon(t)
	out, _, err := d.run(t, true, "", "room", "create", "other")
	if err != nil || !strings.Contains(out, "Note: "+node.RoomOutboundNote+".") || strings.Contains(out, "a2p2 room invite") {
		t.Fatalf("create: %q %v", out, err)
	}
}

// status and net check carry the same hint on their outbound-only line.
func TestStatusAndNetCheckOnAnOutboundOnlyMachineSayWhereToInviteFrom(t *testing.T) {
	d := outboundDaemon(t)
	for _, args := range [][]string{{"status"}, {"net", "check"}} {
		out, serr, err := d.run(t, true, "", args[0], args[1:]...)
		if err != nil || !strings.Contains(out+serr, "outbound only") || !strings.Contains(out+serr, "invite and approve joins from an admin that listens") {
			t.Fatalf("%v: %q %q %v", args, out, serr, err)
		}
	}
}

// doctor's network line says it too.
func TestDoctorOnAnOutboundOnlyMachineSaysWhereToInviteFrom(t *testing.T) {
	d := newDaemonForCLIWith(t, withOutboundStatus())
	connectDaemon = func(context.Context, string) (*localapi.Client, error) {
		return nil, errors.New("the test's client is set")
	}
	t.Cleanup(func() { connectDaemon = daemon.Connect })
	c := newCmd(context.Background(), "doctor")
	c.home = t.TempDir()
	if err := os.Chmod(c.home, 0o700); err != nil {
		t.Fatal(err)
	}
	c.cl = d.cl
	var buf bytes.Buffer
	o := harness.Options{HomeDir: t.TempDir(), StateDir: t.TempDir(), Binary: "/opt/a2p2", OS: "linux",
		LookPath: func(string) (string, error) { return "", errors.New("not on PATH") }}
	_ = runDoctor(c, &buf, o)
	if !strings.Contains(buf.String(), "invite and approve joins from an admin that listens") {
		t.Fatalf("doctor: %s", buf.String())
	}
}
