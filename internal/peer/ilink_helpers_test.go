package peer

// A test client of the inspectable link built from core's link code (L2)
// alone, a fake node behind the server, and a clock the tests can move.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

// ilinkFake is the node behind a link server: keys and current members
// set by the test, a pull that answers same, a join that records the key
// and source it was given, and one file served and received in memory.
type ilinkFake struct {
	mu      sync.Mutex
	keys    map[string]*core.PublicKey
	members map[string]bool
	pullErr *node.PullError
	joinKey *core.PublicKey
	joinSrc string
	join    *node.JoinReply // what Handle answers, if set
	file    []byte          // what ServeGet serves
	revoked bool            // ServeGet's lease has already ended
	accept  string          // ServeGet answers 202 with this state
	// hold, for a pull with wait_ms, is how long it is held before its
	// answer; holdCtx holds it until its context ends.
	hold    time.Duration
	holdCtx bool
	got     []byte // what ServePut received, in order
	pulls   atomic.Int64
	joins   atomic.Int64
	gets    atomic.Int64
	puts    atomic.Int64
}

func newILinkFake() *ilinkFake {
	return &ilinkFake{keys: map[string]*core.PublicKey{}, members: map[string]bool{}}
}

// member makes k's node a current member (and its key known).
func (f *ilinkFake) member(k *core.PublicKey) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keys[k.NodeID()], f.members[k.NodeID()] = k, true
}

// former makes k's node known to a log but a member of no room.
func (f *ilinkFake) former(k *core.PublicKey) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keys[k.NodeID()] = k
	delete(f.members, k.NodeID())
}

func (f *ilinkFake) KeyOf(n string) *core.PublicKey {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.keys[n]
}

func (f *ilinkFake) IsCurrentMember(n string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.members[n]
}

func (f *ilinkFake) Serve(ctx context.Context, _ string, q *node.PullRequest) (*node.PullResponse, error) {
	f.pulls.Add(1)
	f.mu.Lock()
	pe, hold, holdCtx := f.pullErr, f.hold, f.holdCtx
	f.mu.Unlock()
	if pe != nil {
		return nil, pe
	}
	if q.WaitMS > 0 && holdCtx {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if q.WaitMS > 0 && hold > 0 {
		select {
		case <-time.After(hold):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &node.PullResponse{V: node.PullVersion, Same: true, Log: node.PullLog{Heads: q.Log.Heads}}, nil
}

func (f *ilinkFake) Handle(_ context.Context, key *core.PublicKey, source string, _ []byte) node.JoinReply {
	f.joins.Add(1)
	f.mu.Lock()
	f.joinKey, f.joinSrc = key, source
	join := f.join
	f.mu.Unlock()
	if join != nil {
		return *join
	}
	return node.JoinReply{Status: http.StatusOK, Body: []byte(`{"state":"pending"}`)}
}

func (f *ilinkFake) ServeGet(_ context.Context, _ string, q node.FileGet) (*node.FileServe, error) {
	f.gets.Add(1)
	f.mu.Lock()
	data, accept := f.file, f.accept
	f.mu.Unlock()
	if accept != "" {
		return &node.FileServe{Status: http.StatusAccepted, State: accept, RetryAfter: 5 * time.Second}, nil
	}
	if data == nil || q.SHA384 != core.HashHex(data) {
		return nil, node.ErrNotHeldFile
	}
	if q.Offset >= int64(len(data)) {
		return nil, &node.PullError{Status: 416, Code: node.CodeBadRange}
	}
	n := min(int64(len(data))-q.Offset, core.FileChunk)
	st := http.StatusPartialContent
	if q.Offset == 0 && n == int64(len(data)) {
		st = http.StatusOK
	}
	done := make(chan struct{})
	f.mu.Lock()
	if f.revoked {
		close(done)
	}
	f.mu.Unlock()
	return &node.FileServe{Status: st, Total: int64(len(data)), Offset: q.Offset, Length: n,
		Body: io.NopCloser(bytes.NewReader(data[q.Offset : q.Offset+n])), Done: done}, nil
}

func (f *ilinkFake) ServePut(_ context.Context, _ string, q node.FilePut, body io.Reader) (int64, error) {
	f.puts.Add(1)
	b, err := io.ReadAll(io.LimitReader(body, q.Length))
	if err != nil || int64(len(b)) != q.Length {
		return 0, errors.New("short")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if q.Offset == 0 {
		f.got = nil
	}
	if q.Offset != int64(len(f.got)) {
		return 0, &node.PullError{Status: 416, Code: node.CodeBadRange}
	}
	f.got = append(f.got, b...)
	return int64(len(f.got)), nil
}

// tclock is a wall clock a test can step either way.
type tclock struct{ off atomic.Int64 }

func (c *tclock) now() time.Time        { return time.Now().Add(time.Duration(c.off.Load())) }
func (c *tclock) step(d time.Duration)  { c.off.Add(int64(d)) }
func (c *tclock) set(off time.Duration) { c.off.Store(int64(off)) }

// ilinkTS is a link server on loopback.
type ilinkTS struct {
	s     *ILinkServer
	id    *Identity
	f     *ilinkFake
	clock *tclock
	addr  string
	url   string // http://addr, the prefix included
	stop  func()
}

// startILink serves a new link server for f on loopback until the test
// ends (or stop), under prefix ("" for none).
func startILink(t testing.TB, f *ilinkFake, prefix string) *ilinkTS {
	t.Helper()
	return startILinkAs(t, &Identity{Key: newTestKey()}, f, prefix, &tclock{}, nil)
}

// startILinkAs is startILink with the server's identity and clock given,
// and prep, if set, run on the server before it serves.
func startILinkAs(t testing.TB, id *Identity, f *ilinkFake, prefix string, clock *tclock, prep func(*ILinkServer)) *ilinkTS {
	t.Helper()
	var run [16]byte
	_, _ = rand.Read(run[:])
	s := newILinkServer(id, f, hex.EncodeToString(run[:]), clock.now)
	if prep != nil {
		prep(s)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- ServeILink(ctx, ln, s) }()
	var once sync.Once
	stop := func() {
		once.Do(func() {
			cancel()
			if err := <-done; err != nil {
				t.Errorf("ServeILink: %v", err)
			}
		})
	}
	t.Cleanup(stop)
	return &ilinkTS{s: s, id: id, f: f, clock: clock, addr: ln.Addr().String(),
		url: "http://" + ln.Addr().String() + prefix, stop: stop}
}

// ilinkTC is a requester built from core alone.
type ilinkTC struct {
	key     *core.PrivateKey
	node    string
	withKey bool // send `key`
	hc      *http.Client
}

func newILinkTC() *ilinkTC {
	k := newTestKey()
	return &ilinkTC{key: k, node: k.NodeID(), hc: &http.Client{Timeout: 20 * time.Second,
		Transport: &http.Transport{DisableCompression: true, Proxy: nil}}}
}

func ilinkNonce() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// auth is a request's AUTH for ts, fresh by ts's clock.
func (c *ilinkTC) auth(ts *ilinkTS, route string, body, chunk []byte) core.ILinkRequestAuth {
	a := core.ILinkRequestAuth{Route: route, Aud: ts.s.node, Nonce: ilinkNonce(), Time: core.ILinkTime(ts.clock.now()),
		Node: c.node, Run: ts.s.run, BodyHash: core.ILinkHash(body)}
	if route == core.ILinkJoin || c.withKey {
		a.Key = core.ILinkKey(c.key.Public())
	}
	if len(chunk) > 0 {
		a.ChunkHash, a.ChunkLen = core.ILinkHash(chunk), int64(len(chunk))
	}
	return a
}

// seal signs a and writes the envelope; it returns the envelope and the
// AUTH octets.
func (c *ilinkTC) seal(t testing.TB, a core.ILinkRequestAuth, body, chunk []byte) ([]byte, []byte) {
	t.Helper()
	enc, err := a.Encode()
	if err != nil {
		t.Fatal(err)
	}
	sig, err := core.SignILinkRequest(c.key, enc)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := core.WriteILinkEnvelope(&buf, enc, sig, body, chunk); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), enc
}

// ilinkResp is an answer as the test client reads it.
type ilinkResp struct {
	status int
	signed bool
	closed bool // no answer at all
	code   string
	auth   core.ILinkResponseAuth
	body   []byte
	chunk  []byte
}

// post sends env to route at ts and reads the answer; reqAuth is the AUTH
// a signed answer must answer, op the file operation ("" otherwise).
func (c *ilinkTC) post(t testing.TB, ts *ilinkTS, route string, env, reqAuth []byte, op string) ilinkResp {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, ts.url+ILinkRoutePath+route, bytes.NewReader(env))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return ilinkResp{closed: true}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		t.Fatal(err)
	}
	return readILinkResp(t, ts, route, resp.StatusCode, raw, reqAuth, op)
}

// readILinkResp reads an answer: a signed envelope, verified under ts's
// key and checked against the request, or an unsigned error.
func readILinkResp(t testing.TB, ts *ilinkTS, route string, status int, raw, reqAuth []byte, op string) ilinkResp {
	t.Helper()
	r := ilinkResp{status: status}
	br := bufio.NewReader(bytes.NewReader(raw))
	hd, err := core.ReadILinkHead(br)
	if err != nil {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &e) != nil || len(raw) > core.ILinkErrorMax {
			t.Fatalf("unsigned answer %d is not an error object: %q", status, raw)
		}
		r.code = e.Error
		return r
	}
	a, err := core.ParseILinkResponseAuth(hd.Auth)
	if err != nil {
		t.Fatalf("response auth: %v", err)
	}
	if !core.VerifyILinkResponse(ts.id.Key.Public(), hd.Auth, hd.Sig) {
		t.Fatal("response signature does not verify")
	}
	if a.Route != route || a.Node != ts.s.node || a.Status != status || a.Run != ts.s.run || !a.Answers(reqAuth) {
		t.Fatalf("response does not fit its request: %+v (status %d)", a, status)
	}
	r.signed, r.auth = true, a
	if route == core.ILinkFile {
		params, sum, err := core.ReadILinkFileParams(br)
		if err != nil || sum != a.BodyHash {
			t.Fatalf("file answer: %v", err)
		}
		chunk, csum, err := core.ReadILinkChunk(br, a.ChunkLen)
		if err != nil || int64(len(chunk)) != a.ChunkLen || len(chunk) > 0 && csum != a.ChunkHash {
			t.Fatalf("file chunk: %v", err)
		}
		ans, err := core.ParseILinkFileAnswer(op, status, params)
		if err != nil || core.CheckILinkFileAnswer(op, a, ans) != nil {
			t.Fatalf("file answer %q: %v", params, err)
		}
		r.body, r.chunk, r.code = params, chunk, ans.Error
		return r
	}
	body, sum, err := core.ReadILinkJSONBody(br, core.ILinkBodyMax(route, true))
	if err != nil || sum != a.BodyHash {
		t.Fatalf("answer body: %v", err)
	}
	r.body = body
	var e struct {
		Error string `json:"error"`
	}
	if status >= 400 && json.Unmarshal(body, &e) == nil {
		r.code = e.Error
	}
	return r
}

// hello asks ts for its identity, time and run.
func (c *ilinkTC) hello(t testing.TB, ts *ilinkTS) ilinkResp {
	t.Helper()
	a := core.ILinkRequestAuth{Route: core.ILinkHello, Aud: ts.s.node, Nonce: ilinkNonce(), Time: core.ILinkTime(time.Now())}
	enc, err := a.Encode()
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := core.WriteILinkEnvelope(&buf, enc, nil, []byte(core.ILinkHelloRequestBody), nil); err != nil {
		t.Fatal(err)
	}
	return c.post(t, ts, core.ILinkHello, buf.Bytes(), enc, "")
}

// pullBody is an opening pull request's BODY.
func pullBody(t testing.TB) []byte {
	t.Helper()
	b, err := json.Marshal(opening())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// pull sends one signed pull to ts.
func (c *ilinkTC) pull(t testing.TB, ts *ilinkTS) ilinkResp {
	t.Helper()
	body := pullBody(t)
	env, enc := c.seal(t, c.auth(ts, core.ILinkPull, body, nil), body, nil)
	return c.post(t, ts, core.ILinkPull, env, enc, "")
}

// rawRequest is a POST of a declared length to path at addr, written by
// hand, of which only prefix is sent; the connection stays open.
func rawRequest(t testing.TB, addr, path string, length int, prefix []byte) net.Conn {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	head := "POST " + path + " HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\nContent-Length: " +
		strconv.Itoa(length) + "\r\n\r\n"
	if _, err := c.Write(append([]byte(head), prefix...)); err != nil {
		t.Fatal(err)
	}
	return c
}

// waitFor polls cond for up to 10 s.
func waitFor(t testing.TB, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// setVar sets *p to v for the rest of the test.
func setVar[T any](t testing.TB, p *T, v T) {
	old := *p
	*p = v
	t.Cleanup(func() { *p = old })
}
