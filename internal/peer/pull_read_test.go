package peer

import (
	"errors"
	"net/url"
	"testing"

	"github.com/wallter/a2p2/internal/node"
)

func TestARedirectRefusalIsNotATransportFailure(t *testing.T) {
	cl := NewPullClient(newID(t), node.NewAddrBook())
	t.Cleanup(cl.Close)
	hc := cl.client(newID(t).NodeID())
	if err := hc.CheckRedirect(nil, nil); !errors.Is(err, errRedirect) {
		t.Fatalf("CheckRedirect: %v", err)
	}
	wrapped := markDoError(&url.Error{Op: "Post", URL: "https://x", Err: errRedirect})
	if node.TransportFailure(wrapped) || !errors.Is(wrapped, errRedirect) {
		t.Fatalf("a redirect refusal counted as transport: %v", wrapped)
	}
	if !node.TransportFailure(markDoError(errors.New("connection reset"))) {
		t.Fatal("a reset was not marked as transport")
	}
}

