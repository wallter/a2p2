package main

import (
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
)

// A machine that only dials out cannot issue an invite, and the CLI says
// where to issue it instead; the refusal keeps its stable code.
func TestAnOutboundOnlyMachineCannotInviteAndIsToldToUseTheHubThroughTheCLI(t *testing.T) {
	cliHome(t)
	cliTestNetwork = node.Network{State: node.NetworkOutbound}
	t.Cleanup(func() { cliTestNetwork = node.Network{} })
	d := newDaemonForCLIWith(t, nil)
	_, serr, err := d.run(t, true, "", "room", "invite", "team")
	if err == nil || !strings.Contains(err.Error()+serr, node.InviteOutboundText) {
		t.Fatalf("invite: %q %v", serr, err)
	}
}

func TestARoomCreatedOnAnOutboundOnlyMachineSaysNoOneCanJoinYetThroughTheCLI(t *testing.T) {
	cliHome(t)
	cliTestNetwork = node.Network{State: node.NetworkOutbound}
	t.Cleanup(func() { cliTestNetwork = node.Network{} })
	d := newDaemonForCLIWith(t, nil)
	out, _, err := d.run(t, true, "", "room", "create", "other")
	if err != nil || !strings.Contains(out, "Note: "+node.RoomOutboundNote+".") {
		t.Fatalf("create: %q %v", out, err)
	}
}
