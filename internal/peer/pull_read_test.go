package peer

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/wire"
)

func TestARedirectRefusalIsNotATransportFailure(t *testing.T) {
	t.Parallel()
	cl := NewPullClient(newID(t), addrbook.NewBook())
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

func TestAnErrorStatusWhoseBodyBreaksKeepsItsStatusAndRetryAfter(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "120")
		w.Header().Set("Content-Length", "200")
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte("{"))
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}))
	t.Cleanup(srv.Close)
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = readPull(resp)
	var pe *wire.PullError
	if !errors.As(err, &pe) || pe.Status != http.StatusTooManyRequests || pe.RetryAfter != 120*time.Second {
		t.Fatalf("%#v", err)
	}
	if node.TransportFailure(err) {
		t.Fatal("a 429 with a broken body was a transport failure")
	}
}
