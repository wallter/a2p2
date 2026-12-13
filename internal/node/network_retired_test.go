package node

import (
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

// A networking decision taken for the proxy or the link (D80, D81) did not
// allow dialling directly; with both removed (D114) it is off until the
// person decides again, not outbound without them.
func TestADecisionForTheRemovedProxyOrLinkIsOff(t *testing.T) {
	for _, role := range []string{"proxy", "link", "link link_only"} {
		n := networkOf(store.Request{ID: "q1", Kind: store.RequestNetwork, Action: NetworkOutbound, Role: role})
		if n.State != NetworkOff {
			t.Errorf("role %q: %s", role, n.State)
		}
	}
	if n := networkOf(store.Request{ID: "q2", Kind: store.RequestNetwork, Action: NetworkOutbound}); n.State != NetworkOutbound {
		t.Errorf("plain outbound: %s", n.State)
	}
}
