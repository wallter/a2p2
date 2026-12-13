package node_test

import (
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
)

// A machine whose join this machine's person confirmed, and that this
// machine has not heard from yet, carries when it was confirmed (D109,
// review 10): status shows it as joined and not heard from yet. Only this
// machine's own confirmation counts, by its own clock: a signed entry, a
// promotion or a time another machine wrote never does, so the other
// side of the join, which confirmed nothing, carries none. Once this
// machine has heard from it, Joined is left out.
func TestAMachineWhoseJoinWasJustConfirmedCarriesWhenUntilHeardFrom(t *testing.T) {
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
	// Once Far has heard from Here, its Joined is left out.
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
