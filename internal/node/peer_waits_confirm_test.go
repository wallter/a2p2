package node_test

import (
	"testing"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
)

// A machine whose join waits for this machine's person: it invites itself
// back in (a rejoin of a machine still a member), its join waits on Far's
// person, and Far's status marks it as waiting for the confirm — what the
// person must do — rather than as a peer that merely has not answered.
func TestStatusShowsAMachineWhoseJoinWaitsForYourConfirm(t *testing.T) {
	p := surfacetest.NewPair(t)
	ctx := t.Context()
	// Far invites Here again; Here, still a member, accepts. The join is a
	// rejoin: no entry is signed until Far's person confirms it.
	inv, err := p.Far.S.Invite(ctx, p.Room, node.RoleMember, true)
	if err != nil {
		t.Fatal(err)
	}
	pv, err := p.Here.S.JoinPreview(ctx, inv.Token, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Here.S.JoinAccept(ctx, inv.Token, pv.ID, 0, false); err != nil {
		t.Fatal(err)
	}
	qs, err := p.Far.S.Waiting(ctx)
	if err != nil || len(qs) != 1 || qs[0].Action != node.ActionRejoin {
		t.Fatalf("requests %+v %v", qs, err)
	}
	// Status marks Here as waiting for the confirm.
	st, err := p.Far.S.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var here *node.PeerView
	for i := range st.Peers {
		if st.Peers[i].Node == p.Here.ID {
			here = &st.Peers[i]
		}
	}
	if here == nil {
		t.Fatalf("Here is not a peer of Far: %+v", st.Peers)
	}
	if !here.WaitsConfirm {
		t.Errorf("peer %s: WaitsConfirm false, want true", here.Node)
	}
	// Once the person confirms, the machine is no longer waiting.
	if _, err := p.Far.S.Confirm(ctx, qs[0].ID, true, false, "", qs[0].Text); err != nil {
		t.Fatal(err)
	}
	st, err = p.Far.S.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, pe := range st.Peers {
		if pe.Node == p.Here.ID && pe.WaitsConfirm {
			t.Errorf("after the confirm, peer %s still waits: %+v", pe.Node, pe)
		}
	}
}
