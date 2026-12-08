package peer

// The link client's end-to-end rig: L3's server (newILinkServer,
// ServeILink) in-process on loopback, behind a plain-HTTP front that
// stands for the network's intermediary (an inspecting proxy or a
// hosting ingress). The front forwards every request as it is, records
// the request AUTHs it reads (as an inspector can), and lets a test act
// as the intermediary: answer on its own, change an answer in transit,
// or cut a request. Server behaviour comes from the real server only.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

// linkH is the node behind the real server: ilinkFake, with the pull and
// upload optionally replaced by a test.
type linkH struct {
	*ilinkFake
	serve func(ctx context.Context, from string, q *node.PullRequest) (*node.PullResponse, error)
	put   func(ctx context.Context, from string, q node.FilePut, body io.Reader) (int64, error)
	mu    sync.Mutex
	from  []string // the requester of each pull, as the server gave it
}

func (h *linkH) Serve(ctx context.Context, from string, q *node.PullRequest) (*node.PullResponse, error) {
	h.mu.Lock()
	h.from = append(h.from, from)
	serve := h.serve
	h.mu.Unlock()
	if serve != nil {
		return serve(ctx, from, q)
	}
	return h.ilinkFake.Serve(ctx, from, q)
}

func (h *linkH) ServePut(ctx context.Context, from string, q node.FilePut, body io.Reader) (int64, error) {
	h.mu.Lock()
	put := h.put
	h.mu.Unlock()
	if put != nil {
		return put(ctx, from, q, body)
	}
	return h.ilinkFake.ServePut(ctx, from, q, body)
}

func (h *linkH) setServe(f func(ctx context.Context, from string, q *node.PullRequest) (*node.PullResponse, error)) {
	h.mu.Lock()
	h.serve = f
	h.mu.Unlock()
}

func (h *linkH) setPut(f func(ctx context.Context, from string, q node.FilePut, body io.Reader) (int64, error)) {
	h.mu.Lock()
	h.put = f
	h.mu.Unlock()
}

// The fake's fields, under its lock.
func (h *linkH) setFile(b []byte) {
	h.ilinkFake.mu.Lock()
	h.ilinkFake.file = b
	h.ilinkFake.mu.Unlock()
}
func (h *linkH) setPullErr(e *node.PullError) {
	h.ilinkFake.mu.Lock()
	h.ilinkFake.pullErr = e
	h.ilinkFake.mu.Unlock()
}
func (h *linkH) received() []byte {
	h.ilinkFake.mu.Lock()
	defer h.ilinkFake.mu.Unlock()
	return append([]byte(nil), h.ilinkFake.got...)
}
func (h *linkH) joined() (*core.PublicKey, string) {
	h.ilinkFake.mu.Lock()
	defer h.ilinkFake.mu.Unlock()
	return h.ilinkFake.joinKey, h.ilinkFake.joinSrc
}

func (h *linkH) froms() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.from...)
}

// realLink is a real link server and its front.
type realLink struct {
	t     *testing.T
	id    *Identity
	node  string
	h     *linkH
	clock *tclock
	addr  string // the server's listener
	stop  func()
	front *httptest.Server
	url   string // the front's URL: what clients dial

	// Hooks of the intermediary. before runs first (r.Body holds the
	// request's bytes); true: it answered. after may change an answer in
	// transit. cut, if set, cuts a pull request after that long.
	mu     sync.Mutex
	before func(w http.ResponseWriter, r *http.Request, route string) bool
	after  func(route string, h http.Header, env []byte) []byte
	cut    time.Duration
	heads  []core.ILinkRequestAuth
	hellos int
	sent   [][]byte // answers forwarded, after `after`
}

// newRealLink serves the link as id (nil: a new one) with a fresh node.
func newRealLink(t *testing.T, id *Identity) *realLink {
	t.Helper()
	if id == nil {
		id = newID(t)
	}
	r := &realLink{t: t, id: id, node: id.NodeID(), h: &linkH{ilinkFake: newILinkFake()}, clock: &tclock{}}
	r.serve("127.0.0.1:0")
	tr := &http.Transport{Proxy: nil, DisableCompression: true}
	t.Cleanup(tr.CloseIdleConnections)
	r.front = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) { r.forward(w, q, tr) }))
	t.Cleanup(r.front.Close)
	r.url = r.front.URL
	return r
}

// serve starts a server with a new run on addr.
func (r *realLink) serve(addr string) {
	var ln net.Listener
	var err error
	for range 50 { // the same port again after a restart
		if ln, err = net.Listen("tcp", addr); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		r.t.Fatal(err)
	}
	var run [16]byte
	_, _ = rand.Read(run[:])
	s := newILinkServer(r.id, r.h, hex.EncodeToString(run[:]), r.clock.now)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- ServeILink(ctx, ln, s) }()
	var once sync.Once
	stop := func() { once.Do(func() { cancel(); <-done }) }
	r.t.Cleanup(stop)
	r.mu.Lock()
	r.addr, r.stop = ln.Addr().String(), stop
	r.mu.Unlock()
}

// restart stops the server and starts it again at the same address: a
// new run.
func (r *realLink) restart() {
	r.mu.Lock()
	addr, stop := r.addr, r.stop
	r.mu.Unlock()
	stop()
	r.serve(addr)
}

func (r *realLink) member(id *Identity) { r.h.member(id.Key.Public()) }

func (r *realLink) setBefore(f func(w http.ResponseWriter, q *http.Request, route string) bool) {
	r.mu.Lock()
	r.before = f
	r.mu.Unlock()
}

func (r *realLink) setAfter(f func(route string, h http.Header, env []byte) []byte) {
	r.mu.Lock()
	r.after = f
	r.mu.Unlock()
}

func (r *realLink) allHeads() []core.ILinkRequestAuth {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]core.ILinkRequestAuth(nil), r.heads...)
}

func (r *realLink) helloCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.hellos
}

func (r *realLink) forward(w http.ResponseWriter, q *http.Request, tr *http.Transport) {
	body, err := io.ReadAll(io.LimitReader(q.Body, 20<<20))
	if err != nil {
		return
	}
	route := q.URL.Path[strings.LastIndex(q.URL.Path, "/")+1:]
	r.mu.Lock()
	if head, err := core.ReadILinkHead(bufio.NewReader(bytes.NewReader(body))); err == nil {
		if a, err := core.ParseILinkRequestAuth(head.Auth); err == nil {
			r.heads = append(r.heads, a)
			if a.Route == core.ILinkHello {
				r.hellos++
			}
		}
	}
	before, after, cut, addr := r.before, r.after, r.cut, r.addr
	r.mu.Unlock()
	if before != nil {
		q.Body = io.NopCloser(bytes.NewReader(body))
		if before(w, q, route) {
			return
		}
	}
	ctx := q.Context()
	if cut > 0 && route == core.ILinkPull {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, cut)
		defer cancel()
	}
	out, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+addr+q.URL.Path, bytes.NewReader(body))
	if err != nil {
		panic(http.ErrAbortHandler)
	}
	out.Header = q.Header.Clone()
	resp, err := tr.RoundTrip(out)
	if err != nil {
		panic(http.ErrAbortHandler) // the intermediary cuts the request
	}
	defer resp.Body.Close()
	env, err := io.ReadAll(resp.Body)
	if err != nil {
		panic(http.ErrAbortHandler)
	}
	for k, v := range resp.Header {
		w.Header()[k] = v
	}
	if after != nil {
		env = after(route, w.Header(), env)
	}
	r.mu.Lock()
	r.sent = append(r.sent, env)
	r.mu.Unlock()
	if w.Header().Get("Transfer-Encoding") == "" {
		w.Header().Set("Content-Length", strconv.Itoa(len(env)))
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(env)
}

// realPair is a client machine that is a member at a real link server.
func realPair(t *testing.T) (*ILinkClient, *realLink, *Identity) {
	t.Helper()
	r := newRealLink(t, nil)
	me := newID(t)
	r.member(me)
	c := NewILinkClient(me)
	t.Cleanup(c.Close)
	return c, r, me
}
