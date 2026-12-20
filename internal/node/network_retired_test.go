package node

import (
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

func TestADecisionForTheRemovedProxyOrLinkIsOff(t *testing.T) {
	t.Parallel()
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
