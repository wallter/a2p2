package peer

// Tests added after the security review of the link server: held pulls,
// body slots, the verification gate, step 0 and 2's limits, the file
// route's edges and the answers' headers.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

// waitingPull sends a waiting pull (wait_ms 25 s) to ts.
func (c *ilinkTC) waitingPull(t testing.TB, ts *ilinkTS) ilinkResp {
	t.Helper()
	q := opening()
	q.WaitMS = 25000
	body, _ := json.Marshal(q)
	env, enc := c.seal(t, c.auth(ts, core.ILinkPull, body, nil), body, nil)
	return c.post(t, ts, core.ILinkPull, env, enc, "")
}

// A waiting pull held longer than the body's read deadline still gets its
// answer: the deadline is cleared once the body is read.
//
// Requirements: N1; PROTOCOL 11.10
func TestILinkWaitingPullOutlastsTheBodyDeadline(t *testing.T) {
	setVar(t, &ilinkBodyTimeout, 200*time.Millisecond)
	f := newILinkFake()
	f.hold = time.Second
	ts := startILink(t, f, "")
	c := newILinkTC()
	f.member(c.key.Public())
	start := time.Now()
	r := c.waitingPull(t, ts)
	if r.status != 200 || !r.signed || time.Since(start) < time.Second {
		t.Fatalf("held pull: %+v after %v", r, time.Since(start))
	}
}

// Stopping the listener ends a held pull at once with a signed 503.
//
// Requirements: N1; PROTOCOL 11.10
func TestILinkShutdownReleasesAHeldPull(t *testing.T) {
	f := newILinkFake()
	f.holdCtx = true
	ts := startILink(t, f, "")
	c := newILinkTC()
	f.member(c.key.Public())
	got := make(chan ilinkResp, 1)
	go func() { got <- c.waitingPull(t, ts) }()
	waitFor(t, "the pull held", func() bool { return f.pulls.Load() == 1 })
	start := time.Now()
	ts.stop()
	select {
	case r := <-got:
		if r.status != 503 || !r.signed || r.code != "unavailable" {
			t.Fatalf("held pull at shutdown: %+v", r)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the held pull outlived the listener")
	}
	if d := time.Since(start); d > 4*time.Second {
		t.Fatalf("shutdown took %v", d)
	}
}

// stall sends c's pull to ts with its head and 5 bytes of BODY, and leaves
// it there; it returns the connection.
func (c *ilinkTC) stall(t testing.TB, ts *ilinkTS) net.Conn {
	t.Helper()
	body := pullBody(t)
	env, _ := c.seal(t, c.auth(ts, core.ILinkPull, body, nil), body, nil)
	conn := rawRequest(t, ts.addr, "/l/v3/pull", len(env), env[:headLen(env)+5])
	t.Cleanup(func() { conn.Close() })
	return conn
}

// signedRefusals counts, on each of conns, an answer that is a signed 503.
func signedRefusals(conns []net.Conn) *atomic.Int64 {
	var n atomic.Int64
	for _, c := range conns {
		go func() {
			resp, err := http.ReadResponse(bufio.NewReader(c), nil)
			if err != nil {
				return
			}
			defer resp.Body.Close()
			if _, err := core.ReadILinkHead(bufio.NewReader(resp.Body)); err == nil && resp.StatusCode == 503 {
				n.Add(1)
			}
		}()
	}
	return &n
}

// Strangers that stall their bodies hold at most 4 body slots between
// them; a current member still pulls.
//
// Requirements: N1; PROTOCOL 11.6
func TestILinkStrangerBodyStallsLeaveMembersTheirSlots(t *testing.T) {
	setVar(t, &ilinkBodyTimeout, 5*time.Second)
	f := newILinkFake()
	ts := startILink(t, f, "")
	var conns []net.Conn
	for range 6 {
		x := newILinkTC()
		x.withKey = true
		conns = append(conns, x.stall(t, ts))
	}
	refused := signedRefusals(conns)
	waitFor(t, "four slots held and two signed refusals", func() bool {
		n, _ := ts.s.slots.strangers()
		return n == 4 && refused.Load() == 2
	})
	if n, b := ts.s.slots.strangers(); n != 4 || b > ilinkBodyStrangerBytes {
		t.Fatalf("strangers hold %d slots, %d bytes", n, b)
	}
	m := newILinkTC()
	f.member(m.key.Public())
	if r := m.pull(t, ts); r.status != 200 {
		t.Fatalf("member: %+v", r)
	}
}

// One node holds at most 2 body reads; a third is refused 503 signed. A
// chunked request reserves its route's whole entity limit less its head.
// The byte limit refuses past its total.
//
// Requirements: N1; PROTOCOL 11.6
func TestILinkBodySlotsPerNodeBytesAndChunkedReservation(t *testing.T) {
	setVar(t, &ilinkBodyTimeout, 5*time.Second)
	f := newILinkFake()
	ts := startILink(t, f, "")
	m := newILinkTC()
	f.member(m.key.Public())
	m.stall(t, ts)
	m.stall(t, ts)
	waitFor(t, "two slots", func() bool { n, _ := ts.s.slots.inUse(); return n == 2 })
	if r := m.pull(t, ts); r.status != 503 || !r.signed || r.auth.RetryAfter < 1 {
		t.Fatalf("third body of one node: %+v", r)
	}

	ts2 := startILink(t, f, "")
	body := pullBody(t)
	env, _ := m.seal(t, m.auth(ts2, core.ILinkPull, body, nil), body, nil)
	head := env[:headLen(env)+5]
	conn := rawChunked(t, ts2.addr, "/l/v3/pull", head)
	defer conn.Close()
	want := core.ILinkEntityMax(core.ILinkPull, false) - int64(headLen(env))
	waitFor(t, "the chunked reservation", func() bool { _, b := ts2.s.slots.inUse(); return b == want })

	setVar(t, &ilinkBodyBytes, 100)
	s := newBodySlots()
	if !s.take("a", 60, true) || s.take("b", 41, true) || !s.take("b", 40, true) {
		t.Fatal("the byte limit")
	}
	s.give("a", 60, true)
	s.give("b", 40, true)
	if n, b := s.inUse(); n != 0 || b != 0 {
		t.Fatalf("given back: %d %d", n, b)
	}

	// The strangers' byte limit binds with stranger slots still free; a
	// member is not held to it, and a stranger's reservation given back
	// lets the next stranger in.
	setVar(t, &ilinkBodyBytes, 1000)
	setVar(t, &ilinkBodyStrangerBytes, 100)
	s = newBodySlots()
	if !s.take("x", 60, false) || s.take("y", 41, false) {
		t.Fatal("the strangers' byte limit did not bind before their slot limit")
	}
	if n, _ := s.strangers(); n != 1 || n >= ilinkBodyStrangerSlots {
		t.Fatalf("strangers hold %d slots", n)
	}
	if !s.take("m", 500, true) {
		t.Fatal("a member was held to the strangers' byte limit")
	}
	s.give("x", 60, false)
	if !s.take("y", 100, false) {
		t.Fatal("a stranger's reservation given back did not let the next in")
	}
}

// rawChunked sends a chunked POST whose first chunk is data, and leaves
// the connection open.
func rawChunked(t testing.TB, addr, path string, data []byte) interface{ Close() error } {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	msg := "POST " + path + " HTTP/1.1\r\nHost: x\r\nTransfer-Encoding: chunked\r\n\r\n" +
		fmt.Sprintf("%x\r\n", len(data)) + string(data) + "\r\n"
	if _, err := conn.Write([]byte(msg)); err != nil {
		t.Fatal(err)
	}
	return conn
}

// The verification gate: ilinkVerifyAtOnce at once; ilinkVerifyQueue may
// wait, each at most ilinkVerifyWait; past the queue, refused at once.
//
// Requirements: N1; PROTOCOL 11.6
func TestILinkVerifyGateQueueAndWait(t *testing.T) {
	setVar(t, &ilinkVerifyAtOnce, 1)
	setVar(t, &ilinkVerifyQueue, 1)
	setVar(t, &ilinkVerifyWait, 300*time.Millisecond)
	g := newVerifyGate()
	if !g.enter(bg) {
		t.Fatal("first")
	}
	var waited atomic.Bool
	done := make(chan bool)
	go func() { ok := g.enter(bg); waited.Store(true); done <- ok }()
	waitFor(t, "one queued", func() bool { return g.queued.Load() == 1 })
	start := time.Now()
	if g.enter(bg) || time.Since(start) > 100*time.Millisecond {
		t.Fatal("past the queue: not refused at once")
	}
	if ok := <-done; ok {
		t.Fatal("the queued one was let in while the gate was held")
	}
	go func() { done <- g.enter(bg) }()
	waitFor(t, "one queued again", func() bool { return g.queued.Load() == 1 })
	g.leave()
	if ok := <-done; !ok {
		t.Fatal("the queued one was not let in when a place came free")
	}
	g.leave()
}

// Request headers past 8 KiB are refused by HTTP before the handler; a
// head that stalls gives back its header admission at the head deadline.
//
// Requirements: N1; PROTOCOL 11.6
func TestILinkOversizedHeadersAndStalledHead(t *testing.T) {
	setVar(t, &ilinkHeadTimeout, 300*time.Millisecond)
	f := newILinkFake()
	ts := startILink(t, f, "")
	conn, err := net.Dial("tcp", ts.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, _ = conn.Write([]byte("POST /l/v3/pull HTTP/1.1\r\nHost: x\r\nX-Pad: " + strings.Repeat("a", 9<<10) + "\r\nContent-Length: 2\r\n\r\n{}"))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err == nil && resp.StatusCode != http.StatusRequestHeaderFieldsTooLarge {
		t.Fatalf("oversized headers: %d", resp.StatusCode)
	}
	a := rawRequest(t, ts.addr, "/l/v3/pull", 7000, []byte(`{"auth":`))
	defer a.Close()
	waitFor(t, "the admission held", func() bool { return len(ts.s.head) == 1 })
	waitFor(t, "the admission given back", func() bool { return len(ts.s.head) == 0 })
	if f.pulls.Load() != 0 {
		t.Fatal("dispatched")
	}
}

// The file route's edges: a get carrying `ch` and `cl`, or bytes after its
// parameters; a put whose chunk is shorter than its `cl`; a 202.
//
// Requirements: T1; PROTOCOL 11.8
func TestILinkFileRouteEdges(t *testing.T) {
	f := newILinkFake()
	ts := startILink(t, f, "")
	c := newILinkTC()
	f.member(c.key.Public())
	data := randBytes(100)
	get := fileParams(t, core.ILinkGet, data, 0)
	env, enc := c.seal(t, c.auth(ts, core.ILinkFile, get, data), get, data)
	if r := c.post(t, ts, core.ILinkFile, env, enc, core.ILinkGet); r.status != 400 || !r.signed || r.code != "bad_request" {
		t.Fatalf("get with ch: %+v", r)
	}
	env, enc = c.seal(t, c.auth(ts, core.ILinkFile, get, nil), get, data)
	if r := c.post(t, ts, core.ILinkFile, env, enc, core.ILinkGet); r.status != 413 || !r.signed {
		t.Fatalf("get with trailing bytes: %+v", r)
	}
	put := fileParams(t, core.ILinkPut, data, 0)
	_, enc = c.seal(t, c.auth(ts, core.ILinkFile, put, data), put, data)
	sig, _ := core.SignILinkRequest(c.key, enc)
	var buf bytes.Buffer
	_ = core.WriteILinkEnvelope(&buf, enc, sig, put, data[:50])
	if r := c.post(t, ts, core.ILinkFile, buf.Bytes(), enc, core.ILinkPut); r.status != 400 || !r.signed {
		t.Fatalf("put with a short chunk: %+v", r)
	}
	if f.gets.Load() != 0 || f.puts.Load() != 0 {
		t.Fatal("dispatched")
	}
	f.mu.Lock()
	f.accept = "not_yet"
	f.mu.Unlock()
	r := c.fileReq(t, ts, core.ILinkGet, data, 0, nil)
	if r.status != 202 || !r.signed || r.auth.RetryAfter != 5 || string(r.body) != `{"state":"not_yet"}` {
		t.Fatalf("202: %+v %q", r, r.body)
	}
}

// postHeaders sends env to route and returns the answer's headers and body.
func postHeaders(t testing.TB, ts *ilinkTS, route string, env []byte) (*http.Response, []byte) {
	t.Helper()
	resp, err := http.Post(ts.url+ILinkRoutePath+route, "application/json", bytes.NewReader(env))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

// Every answer carries Cache-Control: no-store and its Content-Length and
// never Retry-After; a fetched chunk is application/octet-stream; an
// unsigned refusal closes the connection.
//
// Requirements: T2; PROTOCOL 11.11
func TestILinkAnswerHeaders(t *testing.T) {
	f := newILinkFake()
	ts := startILink(t, f, "")
	c := newILinkTC()
	f.member(c.key.Public())
	check := func(name string, resp *http.Response, b []byte, ct string) {
		t.Helper()
		h := resp.Header
		if h.Get("Cache-Control") != "no-store" || h.Get("Content-Length") != fmt.Sprint(len(b)) ||
			h.Get("Retry-After") != "" || h.Get("Content-Type") != ct {
			t.Errorf("%s: %d %v", name, resp.StatusCode, h)
		}
	}
	body := pullBody(t)
	env, _ := c.seal(t, c.auth(ts, core.ILinkPull, body, nil), body, nil)
	resp, b := postHeaders(t, ts, core.ILinkPull, env)
	check("signed 200", resp, b, "application/json")
	resp, b = postHeaders(t, ts, core.ILinkPull, env)
	check("unsigned replay", resp, b, "application/json")
	if !resp.Close {
		t.Error("an unsigned refusal kept the connection")
	}
	data := randBytes(ilinkChunkTest)
	f.mu.Lock()
	f.file = data
	f.mu.Unlock()
	get := fileParams(t, core.ILinkGet, data, 0)
	env, _ = c.seal(t, c.auth(ts, core.ILinkFile, get, nil), get, nil)
	resp, b = postHeaders(t, ts, core.ILinkFile, env)
	check("chunk", resp, b, "application/octet-stream")
	f.mu.Lock()
	f.accept = "not_yet"
	f.pullErr = &node.PullError{Status: 429, Code: node.CodeRateLimited, RetryAfter: 2 * time.Second}
	f.mu.Unlock()
	env, _ = c.seal(t, c.auth(ts, core.ILinkFile, get, nil), get, nil)
	resp, b = postHeaders(t, ts, core.ILinkFile, env)
	check("202", resp, b, "application/json")
	env, _ = c.seal(t, c.auth(ts, core.ILinkPull, body, nil), body, nil)
	resp, b = postHeaders(t, ts, core.ILinkPull, env)
	if resp.StatusCode != 429 {
		t.Fatalf("route 429: %d", resp.StatusCode)
	}
	check("signed 429", resp, b, "application/json")
}

const ilinkChunkTest = 5000

// A `key` of the right form that does not hash to `node` passes the AUTH
// parse and is refused at step 4, where it is parsed once: unsigned 400,
// no verification, the connection closed. Core's encoder refuses to write
// it, so the AUTH is spliced by hand.
//
// Requirements: T2; PROTOCOL 11.5
func TestILinkKeyNotHashingToNodeRefusedAtStepFourWithoutVerifying(t *testing.T) {
	f := newILinkFake()
	ts := startILink(t, f, "")
	c := newILinkTC()
	body := pullBody(t)
	enc, err := c.auth(ts, core.ILinkPull, body, nil).Encode()
	if err != nil {
		t.Fatal(err)
	}
	other := newTestKey()
	enc = append(enc[:len(enc)-1], []byte(`,"key":"`+core.ILinkKey(other.Public())+`"}`)...)
	if _, err := core.ParseILinkRequestAuth(enc); err != nil {
		t.Fatalf("the parse refused a key of the right form: %v", err)
	}
	sig, err := core.SignILinkRequest(c.key, enc)
	if err != nil {
		t.Fatal(err)
	}
	var env bytes.Buffer
	if err := core.WriteILinkEnvelope(&env, enc, sig, body, nil); err != nil {
		t.Fatal(err)
	}
	r := c.post(t, ts, core.ILinkPull, env.Bytes(), enc, "")
	if r.status != 400 || r.signed || r.code != node.CodeBadRequest {
		t.Fatalf("key not hashing to node: %+v", r)
	}
	if ts.s.verifies.Load() != 0 || f.pulls.Load() != 0 {
		t.Fatalf("verifications %d, pulls %d", ts.s.verifies.Load(), f.pulls.Load())
	}
}

// A request refused by a later pre-auth budget gets back the tokens it
// took from the earlier ones: with the verification budget spent, refused
// requests leave the stranger and member budgets as they were.
//
// Requirements: N1; PROTOCOL 11.5, 11.6
func TestILinkARefusedGateSpendsNoTokens(t *testing.T) {
	setVar(t, &ilinkVerifyBurst, 1.0)
	setVar(t, &ilinkVerifyRate, 0.0)
	setVar(t, &ilinkStrangerRate, 0.0)
	setVar(t, &ilinkMemberRate, 0.0)
	f := newILinkFake()
	ts := startILink(t, f, "")
	tokens := func(b *ilinkBucket) float64 { b.mu.Lock(); defer b.mu.Unlock(); return b.tokens }
	s := newILinkTC()
	s.withKey = true
	body := pullBody(t)
	env, enc := s.seal(t, s.auth(ts, core.ILinkPull, body, nil), body, nil)
	if r := s.post(t, ts, core.ILinkPull, env, enc, ""); r.status != 200 {
		t.Fatalf("first: %+v", r)
	}
	before := tokens(ts.s.strange)
	for range 3 {
		env, enc = s.seal(t, s.auth(ts, core.ILinkPull, body, nil), body, nil)
		if r := s.post(t, ts, core.ILinkPull, env, enc, ""); r.status != 503 || r.signed {
			t.Fatalf("verification budget spent: %+v", r)
		}
	}
	if after := tokens(ts.s.strange); after != before {
		t.Fatalf("stranger tokens %v, then %v", before, after)
	}
	m := newILinkTC()
	f.member(m.key.Public())
	for range int(ilinkMemberBurst) + 2 {
		env, enc = m.seal(t, m.auth(ts, core.ILinkPull, body, nil), body, nil)
		if r := m.post(t, ts, core.ILinkPull, env, enc, ""); r.status != 503 {
			t.Fatalf("member past its burst: %+v (a 429 means its tokens were spent)", r)
		}
	}
	if ts.s.verifies.Load() != 1 {
		t.Fatalf("%d verifications", ts.s.verifies.Load())
	}
}

// A request the verification gate refuses, while the budgets still hold
// tokens, gets back its class token and its verification token.
//
// Requirements: N1; PROTOCOL 11.5, 11.6
func TestILinkAGateRefusalRefundsEveryToken(t *testing.T) {
	setVar(t, &ilinkVerifyAtOnce, 1)
	setVar(t, &ilinkVerifyQueue, 0)
	setVar(t, &ilinkVerifyRate, 0.0)
	setVar(t, &ilinkStrangerRate, 0.0)
	setVar(t, &ilinkMemberRate, 0.0)
	f := newILinkFake()
	ts := startILink(t, f, "")
	tokens := func(b *ilinkBucket) float64 { b.mu.Lock(); defer b.mu.Unlock(); return b.tokens }
	if !ts.s.gate.enter(bg) { // the one verifier is busy
		t.Fatal("gate")
	}
	defer ts.s.gate.leave()
	body := pullBody(t)
	x := newILinkTC()
	x.withKey = true
	m := newILinkTC()
	f.member(m.key.Public())
	for _, c := range []*ilinkTC{x, m} {
		v, st := tokens(ts.s.verify), tokens(ts.s.strange)
		env, enc := c.seal(t, c.auth(ts, core.ILinkPull, body, nil), body, nil)
		if r := c.post(t, ts, core.ILinkPull, env, enc, ""); r.status != 503 || r.signed {
			t.Fatalf("gate full: %+v", r)
		}
		if tokens(ts.s.verify) != v || tokens(ts.s.strange) != st || v < 1 {
			t.Fatalf("verify %v then %v, stranger %v then %v", v, tokens(ts.s.verify), st, tokens(ts.s.strange))
		}
	}
	if b := ts.s.members.take(m.node); b == nil || tokens(b) != ilinkMemberBurst-1 {
		t.Fatal("the member's token was not given back")
	}
	if ts.s.verifies.Load() != 0 {
		t.Fatalf("%d verifications", ts.s.verifies.Load())
	}
}

// Forged strangers' requests sent at once verify no more often than the
// failure budget allows: each reserves its failure before verifying. A
// stranger whose signature verifies gives its reservation back.
//
// Requirements: N1; PROTOCOL 11.6
func TestILinkConcurrentStrangersCannotFailPastTheBudget(t *testing.T) {
	setVar(t, &ilinkFailBurst, 2.0)
	setVar(t, &ilinkFailRate, 0.0)
	f := newILinkFake()
	ts := startILink(t, f, "")
	body := pullBody(t)
	for range 3 { // three honest strangers in turn, with a budget of 2
		h := newILinkTC()
		h.withKey = true
		if r := h.pull(t, ts); r.status != 200 {
			t.Fatalf("honest stranger: %+v", r)
		}
	}
	before := ts.s.verifies.Load()
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			x := newILinkTC()
			x.withKey = true
			a := x.auth(ts, core.ILinkPull, body, nil)
			enc, _ := a.Encode()
			sig, _ := core.SignILinkRequest(newTestKey(), enc)
			var buf bytes.Buffer
			_ = core.WriteILinkEnvelope(&buf, enc, sig, body, nil)
			x.post(t, ts, core.ILinkPull, buf.Bytes(), enc, "")
		}()
	}
	wg.Wait()
	if n := ts.s.verifies.Load() - before; n > 2 {
		t.Fatalf("%d forged verifications with a failure budget of 2", n)
	}
}

// A join the join server answers 503 or 429 with no body is sent, signed,
// with the error body of PROTOCOL 11.11, never an empty object.
//
// Requirements: T2; PROTOCOL 11.11
func TestILinkJoinErrorWithoutBodyCarriesTheErrorBody(t *testing.T) {
	f := newILinkFake()
	ts := startILink(t, f, "")
	jb := []byte(`{"v":3,"op":"open"}`)
	for _, c := range []struct {
		status int
		code   string
	}{{503, node.CodeUnavailable}, {429, node.CodeRateLimited}} {
		f.mu.Lock()
		f.join = &node.JoinReply{Status: c.status, RetryAfter: time.Second}
		f.mu.Unlock()
		j := newILinkTC()
		env, enc := j.seal(t, j.auth(ts, core.ILinkJoin, jb, nil), jb, nil)
		r := j.post(t, ts, core.ILinkJoin, env, enc, "")
		var e struct {
			Error string `json:"error"`
		}
		if !r.signed || r.status != c.status || json.Unmarshal(r.body, &e) != nil || e.Error != c.code || r.auth.RetryAfter != 1 {
			t.Fatalf("join %d: %+v %q", c.status, r, r.body)
		}
	}
}

// A key taken from AUTH's `key` is a stranger's even when the node is a
// current member by the time membership is asked (it joined between
// KeyOf and IsCurrentMember): the stranger budget is charged, no member
// bucket is made.
//
// Requirements: T2; PROTOCOL 11.5
func TestILinkAKeyFromAuthStaysAStrangers(t *testing.T) {
	setVar(t, &ilinkStrangerRate, 0.0)
	f := newILinkFake()
	ts := startILink(t, f, "")
	c := newILinkTC()
	c.withKey = true
	f.mu.Lock()
	f.members[c.node] = true // a member, but KeyOf does not know it yet
	f.mu.Unlock()
	before := func() float64 { ts.s.strange.mu.Lock(); defer ts.s.strange.mu.Unlock(); return ts.s.strange.tokens }()
	body := pullBody(t)
	env, enc := c.seal(t, c.auth(ts, core.ILinkPull, body, nil), body, nil)
	if r := c.post(t, ts, core.ILinkPull, env, enc, ""); r.status != 200 {
		t.Fatalf("pull: %+v", r)
	}
	after := func() float64 { ts.s.strange.mu.Lock(); defer ts.s.strange.mu.Unlock(); return ts.s.strange.tokens }()
	if after != before-1 || ts.s.members.size() != 0 {
		t.Fatalf("stranger tokens %v then %v, member buckets %d", before, after, ts.s.members.size())
	}
	if m, s := ts.s.nonces.size(); m != 0 || s != 1 {
		t.Fatalf("nonce caches %d %d, want the strangers'", m, s)
	}
}
