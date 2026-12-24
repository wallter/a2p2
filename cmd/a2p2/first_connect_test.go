package main

import (
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
	"github.com/wallter/a2p2/internal/wire"
)

// A second invite used while the first join still waits: once a member, the
// joining machine shows no join to cancel (cancelling by id would leave the
// room), and the approval says what to do next.
func TestApprovingAJoinSaysHelloAndLeavesNothingToCancel(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	p := surfacetest.NewPair(t)
	room, err := p.Far.S.CreateRoom(ctx, "ops")
	if err != nil {
		t.Fatal(err)
	}
	var last string
	for range 2 {
		inv, err := p.Far.S.Invite(ctx, room.ID, node.RoleMember, false)
		if err != nil {
			t.Fatal(err)
		}
		pv, err := p.Here.S.JoinPreview(ctx, inv.Token)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Here.S.JoinAccept(ctx, inv.Token, pv.ID, 0); err != nil {
			t.Fatal(err)
		}
		last = inv.Token
	}
	qs, err := p.Far.S.Waiting(ctx)
	if err != nil || len(qs) != 2 {
		t.Fatalf("waiting: %+v %v", qs, err)
	}
	far := &daemonForCLI{cl: p.Far.C, s: p.Far.S}
	out, _, err := far.run(t, true, "yes\n", "confirm", qs[1].ID)
	if err != nil || !strings.Contains(out, "\nSay hello: a2p2 send --room ops \"@everyone hello\"\n") {
		t.Fatalf("confirm: %q %v", out, err)
	}
	pv, err := p.Here.S.JoinPreview(ctx, last)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Here.S.JoinAccept(ctx, last, pv.ID, 0); err != nil {
		t.Fatal(err)
	}
	here := &daemonForCLI{cl: p.Here.C, s: p.Here.S}
	out, _, err = here.run(t, true, "", "status")
	if err != nil || !strings.Contains(out, "ops") || strings.Contains(out, "waiting to join") {
		t.Fatalf("status of the member: %q %v", out, err)
	}
}

func TestTheGreetingNeverNamesARoomByALabelThatIsAnotherRoomsID(t *testing.T) {
	t.Parallel()
	id, other := "r_"+strings.Repeat("a", 32), "r_"+strings.Repeat("b", 32)
	for label, want := range map[string]string{"ops": "ops", other: id, "": id, "two words": id} {
		if got := hello(label, id); !strings.Contains(got, "--room "+want+" ") {
			t.Errorf("a room labelled %q: %s, want --room %s", label, got, want)
		}
	}
}

func TestNetCheckOfAnInviteAsksForItAtATerminalAndSaysWhatToDo(t *testing.T) {
	t.Parallel()
	token, err := core.EncodeToken(core.Token{Addrs: []string{"127.0.0.1:1"}})
	if err != nil {
		t.Fatal(err)
	}
	// One line, with no end of input: a person presses Enter, not Ctrl-D.
	out, serr, err := (&daemonForCLI{}).run(t, true, token+"\nmore\n", "net", "check", "--invite")
	if err != nil || !strings.Contains(serr, "Paste the full invite") || !strings.Contains(out, "run a2p2 net on, then join again") {
		t.Fatalf("out %q, stderr %q, err %v", out, serr, err)
	}
	slow := addrAdvice(addrCheckOut{Invite: true, Addrs: []wire.AddrCheck{{Addr: "192.0.2.1:7423", Result: wire.ProbeTimeout}}})
	for _, want := range []string{"must accept connections from this one", "invite from the other computer", "Reaching a machine"} {
		if !strings.Contains(slow, want) {
			t.Errorf("advice on a timeout lacks %q: %s", want, slow)
		}
	}
}
