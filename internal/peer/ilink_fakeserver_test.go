package peer

// A minimal link server for the client's tests, built from the L2 core
// functions alone and following PROTOCOL 11.5's server order and 11.11's
// stage table, with hooks to misbehave. The real server is unit L3
// (ilink_server.go); when it lands, the end-to-end tests move to it.

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

// fakeReq is a request the fake server parsed.
type fakeReq struct {
	route  string
	auth   core.ILinkRequestAuth
	raw    []byte // AUTH octets
	body   []byte
	chunk  []byte
	params core.ILinkFileParams
	at     time.Time
}

// fakeAnswer is what a handler answers: status, BODY, CHUNK, ra.
type fakeAnswer struct {
	st    int
	body  []byte
	chunk []byte
	ra    int
}

type fakeILink struct {
	t    *testing.T
	id   *Identity
	node string
	run  string
	srv  *httptest.Server
	url  string

	// clock is the server's wall clock; skew is added to it.
	skew atomic.Int64 // nanoseconds

	// Handlers by route; nil: a default.
	pull func(from string, q *node.PullRequest) fakeAnswer
	file func(from string, p core.ILinkFileParams, chunk []byte) fakeAnswer
	join func(key *core.PublicKey, body []byte) fakeAnswer
	// before runs first; true: it answered.
	before func(w http.ResponseWriter, r *http.Request, route string) bool
	// after may change a signed answer before it is written: the raw
	// envelope bytes and the headers.
	after func(route string, h http.Header, env []byte) []byte

	mu     sync.Mutex
	keys   map[string]*core.PublicKey // members' keys (a room log here)
	nonces map[string]bool
	reqs   []fakeReq
	heads  []core.ILinkRequestAuth // every request whose AUTH parsed, hellos included
	hellos []fakeReq
	// answerRun, if set, is the run answers carry (another run's answer).
	answerRun string
	sent      [][]byte // signed envelopes written, in order
}

func newFakeILink(t *testing.T) *fakeILink { t.Helper(); return newFakeILinkAs(t, newID(t)) }

// newFakeILinkAs serves the link as id (the machine's pinned key too).
func newFakeILinkAs(t *testing.T, id *Identity) *fakeILink {
	t.Helper()
	f := &fakeILink{t: t, id: id, node: id.NodeID(), keys: map[string]*core.PublicKey{}, nonces: map[string]bool{}}
	n, _ := newNonce()
	f.run = n
	f.srv = httptest.NewServer(f)
	t.Cleanup(f.srv.Close)
	f.url = f.srv.URL // http://127.0.0.1:port: the grammar accepts loopback http
	return f
}

// member makes k's node a member here (a key held in a room log).
func (f *fakeILink) member(id *Identity) {
	f.mu.Lock()
	f.keys[id.NodeID()] = id.Key.Public()
	f.mu.Unlock()
}

func (f *fakeILink) now() time.Time { return time.Now().Add(time.Duration(f.skew.Load())) }

func (f *fakeILink) requests() []fakeReq {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeReq(nil), f.reqs...)
}

func (f *fakeILink) allHeads() []core.ILinkRequestAuth {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]core.ILinkRequestAuth(nil), f.heads...)
}

func (f *fakeILink) helloCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.hellos)
}

// unsigned writes an unsigned refusal as the server does: 11.11's status,
// {"error":code}.
func unsigned(w http.ResponseWriter, st int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(st)
	_, _ = w.Write([]byte(`{"error":"` + code + `"}`))
}

func (f *fakeILink) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	i := strings.LastIndex(r.URL.Path, "/l/v3/")
	if i < 0 || r.Method != http.MethodPost {
		unsigned(w, http.StatusNotFound, "not_found")
		return
	}
	route := r.URL.Path[i+len("/l/v3/"):]
	if f.before != nil && f.before(w, r, route) {
		return
	}
	// Step 1.
	if ce := r.Header.Get("Content-Encoding"); ce != "" && ce != "identity" {
		unsigned(w, http.StatusBadRequest, "bad_request")
		return
	}
	max := core.ILinkEntityMax(route, false)
	if max == 0 {
		unsigned(w, http.StatusNotFound, "not_found")
		return
	}
	br := bufio.NewReaderSize(io.LimitReader(r.Body, max+1), 16<<10)
	// Step 2.
	head, err := core.ReadILinkHead(br)
	if err != nil {
		unsigned(w, http.StatusBadRequest, "bad_request")
		return
	}
	a, err := core.ParseILinkRequestAuth(head.Auth)
	if err != nil || a.Route != route {
		unsigned(w, http.StatusBadRequest, "bad_request")
		return
	}
	fr := fakeReq{route: route, auth: a, raw: head.Auth, at: time.Now()}
	f.mu.Lock()
	f.heads = append(f.heads, a)
	f.mu.Unlock()
	if route == core.ILinkHello {
		if a.Aud != f.node || head.Sig != nil {
			unsigned(w, http.StatusUnauthorized, "wrong_audience")
			return
		}
		body, _, err := core.ReadILinkJSONBody(br, 2)
		if err != nil || string(body) != core.ILinkHelloRequestBody {
			unsigned(w, http.StatusBadRequest, "bad_request")
			return
		}
		f.mu.Lock()
		f.hellos = append(f.hellos, fr)
		f.mu.Unlock()
		f.answer(w, route, head.Auth, "", fakeAnswer{st: 200, body: core.EncodeILinkHelloAnswer(f.now())}, true)
		return
	}
	// Step 3.
	if a.Aud != f.node {
		unsigned(w, http.StatusUnauthorized, "wrong_audience")
		return
	}
	if a.Run != f.run {
		unsigned(w, http.StatusUnauthorized, "stale_run")
		return
	}
	t, _ := core.ParseILinkTime(a.Time)
	if d := f.now().Sub(t); d > core.ILinkWindow || d < -core.ILinkWindow {
		unsigned(w, http.StatusUnauthorized, "clock_skew")
		return
	}
	// Step 4.
	f.mu.Lock()
	key := f.keys[a.Node]
	f.mu.Unlock()
	if a.Key != "" {
		k, err := core.ParseILinkKey(a.Key)
		if err != nil || k.NodeID() != a.Node {
			unsigned(w, http.StatusBadRequest, "bad_request")
			return
		}
		key = k
	}
	if key == nil {
		unsigned(w, http.StatusUnauthorized, "unknown_key")
		return
	}
	// Step 5.
	nk := f.run + a.Node + a.Nonce
	f.mu.Lock()
	seen := f.nonces[nk]
	f.mu.Unlock()
	if seen {
		unsigned(w, http.StatusUnauthorized, "replay")
		return
	}
	// Step 7.
	if !core.VerifyILinkRequest(key, head.Auth, head.Sig) {
		unsigned(w, http.StatusUnauthorized, "bad_signature")
		return
	}
	// Step 8.
	f.mu.Lock()
	seen = f.nonces[nk]
	f.nonces[nk] = true
	f.mu.Unlock()
	if seen {
		f.answer(w, route, head.Auth, a.Node, fakeAnswer{st: 401, body: []byte(`{"error":"replay"}`)}, false)
		return
	}
	// Step 9.
	var ans fakeAnswer
	switch route {
	case core.ILinkFile:
		params, sum, err := core.ReadILinkFileParams(br)
		if err != nil || sum != a.BodyHash {
			f.answer(w, route, head.Auth, a.Node, fakeAnswer{st: 400, body: []byte(`{"error":"bad_hash"}`)}, false)
			return
		}
		chunk, csum, err := core.ReadILinkChunk(br, a.ChunkLen)
		p, perr := core.ParseILinkFileParams(params)
		if err != nil || perr != nil || core.CheckILinkFileRequest(a, p) != nil || int64(len(chunk)) != a.ChunkLen ||
			len(chunk) > 0 && csum != a.ChunkHash {
			f.answer(w, route, head.Auth, a.Node, fakeAnswer{st: 400, body: []byte(`{"error":"bad_hash"}`)}, false)
			return
		}
		fr.body, fr.chunk, fr.params = params, chunk, p
		f.record(fr)
		if f.file != nil {
			ans = f.file(a.Node, p, chunk)
		} else {
			ans = fakeAnswer{st: 404, body: []byte(`{"error":"not_held"}`)}
		}
	default:
		body, sum, err := core.ReadILinkJSONBody(br, core.ILinkBodyMax(route, false))
		if err != nil || sum != a.BodyHash {
			f.answer(w, route, head.Auth, a.Node, fakeAnswer{st: 400, body: []byte(`{"error":"bad_hash"}`)}, false)
			return
		}
		fr.body = body
		f.record(fr)
		// Step 10.
		switch route {
		case core.ILinkPull:
			q, perr := node.DecodePullRequest(body)
			if perr != nil {
				ans = fakeAnswer{st: perr.Status, body: node.PullErrorBody(perr)}
				break
			}
			if f.pull != nil {
				ans = f.pull(a.Node, q)
			} else {
				b, _ := json.Marshal(&node.PullResponse{V: node.PullVersion, Same: true, Log: node.PullLog{Heads: q.Log.Heads}})
				ans = fakeAnswer{st: 200, body: b}
			}
		case core.ILinkJoin:
			if f.join != nil {
				ans = f.join(key, body)
			} else {
				ans = fakeAnswer{st: 200, body: []byte(`{}`)}
			}
		}
	}
	f.answer(w, route, head.Auth, a.Node, ans, false)
}

func (f *fakeILink) record(r fakeReq) {
	f.mu.Lock()
	f.reqs = append(f.reqs, r)
	f.mu.Unlock()
}

// envelope builds a signed answer for a request's AUTH octets.
func (f *fakeILink) envelope(route string, reqAuth []byte, aud string, ans fakeAnswer, hello bool) []byte {
	ra := core.ILinkResponseAuth{Route: route, Node: f.node, Aud: aud, ReqHash: core.ILinkHash(reqAuth),
		Time: core.ILinkTime(f.now()), Run: cmp.Or(f.answerRun, f.run), BodyHash: core.ILinkHash(ans.body), Status: ans.st, RetryAfter: ans.ra}
	if hello {
		ra.Key = core.ILinkKey(f.id.Key.Public())
	}
	if len(ans.chunk) > 0 {
		ra.ChunkHash, ra.ChunkLen = core.ILinkHash(ans.chunk), int64(len(ans.chunk))
	}
	auth, err := ra.Encode()
	if err != nil {
		f.t.Errorf("fake server: response auth: %v", err)
		return nil
	}
	sig, err := core.SignILinkResponse(f.id.Key, auth)
	if err != nil {
		f.t.Errorf("fake server: sign: %v", err)
		return nil
	}
	var b bytes.Buffer
	if err := core.WriteILinkEnvelope(&b, auth, sig, ans.body, ans.chunk); err != nil {
		f.t.Errorf("fake server: envelope: %v", err)
	}
	return b.Bytes()
}

func (f *fakeILink) answer(w http.ResponseWriter, route string, reqAuth []byte, aud string, ans fakeAnswer, hello bool) {
	env := f.envelope(route, reqAuth, aud, ans, hello)
	f.mu.Lock()
	f.sent = append(f.sent, env)
	f.mu.Unlock()
	if len(ans.chunk) > 0 {
		w.Header().Set("Content-Type", "application/octet-stream")
	} else {
		w.Header().Set("Content-Type", "application/json")
	}
	if f.after != nil {
		env = f.after(route, w.Header(), env)
	}
	if w.Header().Get("Content-Length") == "" && w.Header().Get("Transfer-Encoding") == "" {
		w.Header().Set("Content-Length", itoa(len(env)))
	}
	w.WriteHeader(ans.st)
	_, _ = w.Write(env)
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

// linkPair is a client machine and a fake server that knows it.
func linkPair(t *testing.T) (*ILinkClient, *fakeILink, *Identity) {
	t.Helper()
	f := newFakeILink(t)
	me := newID(t)
	f.member(me)
	c := NewILinkClient(me)
	t.Cleanup(c.Close)
	return c, f, me
}

var bgCtx = context.Background()
