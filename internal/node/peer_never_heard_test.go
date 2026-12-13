package node_test

import (
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
)

// A machine this machine admitted and has not heard from yet carries when
// it joined, from the room log: the add entry for one admitted into a
// room, the create entry for the creator of one (D109). Status shows it
// as joined and not heard from yet while the joining is recent; once this
// machine has heard from it, Joined is left out, as status has always
// said when it last heard.
func TestAPeerNeverHeardFromCarriesWhenItWasAdmitted(t *testing.T) {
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
	// The creator of a room Here holds is admitted by its create entry:
	// Here has not heard from Far either, and carries when Far joined.
	st, err = p.Here.S.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	far := peerOf(st, p.Far.ID)
	if far == nil {
		t.Fatalf("Far is not a peer of Here: %+v", st.Peers)
	}
	if !far.LastHeard.IsZero() || far.Joined.IsZero() || time.Since(far.Joined) > node.RecentlyAdmittedFor {
		t.Fatalf("Far: heard %s, joined %s", far.LastHeard, far.Joined)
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
