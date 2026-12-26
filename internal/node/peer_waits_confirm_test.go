package node_test

import (
	"testing"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
)

func TestStatusShowsAMachineWhoseJoinWaitsForYourConfirm(t *testing.T) {
	t.Parallel()
	p := surfacetest.NewPair(t)
	ctx := t.Context()

	room, err := p.Far.Rooms.CreateRoom(ctx, "second")
	if err != nil {
		t.Fatal(err)
	}
	inv, err := p.Far.S.Invite(ctx, room, node.RoleMember, true)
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
	qs, err := p.Far.S.Waiting(ctx)
	if err != nil || len(qs) != 1 || qs[0].Action != node.ActionAdmit {
		t.Fatalf("requests %+v %v", qs, err)
	}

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
