package node_test

import (
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
)

func TestAMachineWhoseJoinWasJustConfirmedCarriesWhenUntilHeardFrom(t *testing.T) {
	t.Parallel()
	p := surfacetest.NewAdmittedPair(t)
	ctx := t.Context()
	st, err := p.Far.S.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	here := peerOf(st, p.Here.ID)
	if here == nil {
		t.Fatalf("Here is not a peer of Far: %+v", st.Peers)
	}
	if !here.LastHeard.IsZero() {
		t.Fatalf("Here was heard from: %s", here.LastHeard)
	}
	if here.Joined.IsZero() || time.Since(here.Joined) > node.RecentlyAdmittedFor {
		t.Fatalf("Here joined at %s, want within %s of now", here.Joined, node.RecentlyAdmittedFor)
	}
	st, err = p.Here.S.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if far := peerOf(st, p.Far.ID); far == nil || !far.Joined.IsZero() {
		t.Fatalf("Far on Here, which confirmed nothing: %+v", far)
	}

	p.Deliver(t)
	st, err = p.Far.S.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	here = peerOf(st, p.Here.ID)
	if here == nil || here.LastHeard.IsZero() || !here.Joined.IsZero() {
		t.Fatalf("after the pull: %+v", here)
	}
}

func peerOf(st node.StatusView, id string) *node.PeerView {
	for i := range st.Peers {
		if st.Peers[i].Node == id {
			return &st.Peers[i]
		}
	}
	return nil
}
