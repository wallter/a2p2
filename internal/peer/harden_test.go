package peer

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

type stalledPutHandler struct {
	started chan struct{}
	unblock chan error
}

func (h *stalledPutHandler) ServeGet(context.Context, string, node.FileGet) (*node.FileServe, error) {
	return nil, node.ErrNotHeldFile
}

func (h *stalledPutHandler) ServePut(_ context.Context, _ string, _ node.FilePut, body io.Reader) (int64, error) {
	close(h.started)
	cl, ok := body.(io.Closer)
	if !ok {
		return 0, io.ErrUnexpectedEOF
	}
	// Trigger a concurrent Close while Read is blocked on the stalled HTTP/1.1 upload.
	go func() {
		time.Sleep(40 * time.Millisecond)
		_ = cl.Close()
	}()
	buf := make([]byte, 64)
	_, err := body.Read(buf)
	h.unblock <- err
	return 0, node.ErrNotHeldFile
}

func TestHTTP1StalledFilePutUnblocksOnBodyClose(t *testing.T) {
	t.Parallel()
	h := &stalledPutHandler{
		started: make(chan struct{}),
		unblock: make(chan error, 1),
	}
	srv := httptest.NewServer(fileRoute(h))
	defer srv.Close()

	sum := sha512.Sum384([]byte("payload"))
	sha := hex.EncodeToString(sum[:])
	msgID := strings.Repeat("a", core.IDHexLen)
	path := filePathOf("r_00000000000000000000000000000000", msgID, sha)

	pr, pw := io.Pipe()
	defer pw.Close()
	req, err := http.NewRequest(http.MethodPut, srv.URL+path, pr)
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = 64
	req.Header.Set("Content-Range", "bytes 0-63/64")

	done := make(chan struct{})
	go func() {
		defer close(done)
		resp, err := srv.Client().Do(req)
		if err == nil {
			resp.Body.Close()
		}
	}()

	select {
	case <-h.started:
	case <-time.After(3 * time.Second):
		t.Fatal("ServePut did not start")
	}
	select {
	case err := <-h.unblock:
		if err == nil {
			t.Fatal("expected read error after body.Close() set read deadline")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stalled HTTP/1.1 PUT did not unblock promptly when body.Close() was called")
	}
	_ = pw.Close()
	<-done
}

func TestPullClientAcquireReleaseIsIdempotent(t *testing.T) {
	t.Parallel()
	key, err := core.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	pc := NewPullClient(&Identity{Key: key}, nil)
	peerID := strings.Repeat("b", core.IDHexLen)

	hc1, rel1 := pc.acquire(peerID)
	hc2, rel2 := pc.acquire(peerID)
	if hc1 != hc2 {
		t.Fatal("expected same cached client for concurrent callers")
	}
	// Double-calling rel1 (e.g. watchdog + defer Close) must only decrement once.
	rel1()
	rel1()
	pc.ResetPeers()

	pc.mu.Lock()
	u := pc.uses[hc2]
	active := 0
	retired := false
	if u != nil {
		active = u.active
		retired = u.retired
	}
	pc.mu.Unlock()
	if active != 1 || !retired {
		t.Fatalf("second active caller lost tracking after double-release: active=%d retired=%v", active, retired)
	}
	rel2()
	pc.mu.Lock()
	_, stillTracked := pc.uses[hc2]
	pc.mu.Unlock()
	if stillTracked {
		t.Fatal("expected retired client entry removed once last active caller released")
	}
}

func TestRetryAfterCapsHostileValues(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		header string
		want   time.Duration
	}{
		{"", 0},
		{"0", 0},
		{"-5", 0},
		{"abc", 0},
		{"120", 120 * time.Second},
		{"3600", core.HolderDelayMax},
		{"86400", core.HolderDelayMax},
		{"9999999999999", core.HolderDelayMax},
	} {
		resp := &http.Response{Header: http.Header{}}
		if tc.header != "" {
			resp.Header.Set("Retry-After", tc.header)
		}
		if got := retryAfter(resp); got != tc.want {
			t.Fatalf("Retry-After=%q: got %v want %v", tc.header, got, tc.want)
		}
	}
}
