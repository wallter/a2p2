package peer

// The inspectable link's server (PROTOCOL 11.5, 11.6, 11.11), driven by
// a requester built from core's link code alone.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net"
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

var tMsg = strings.Repeat("ab", 32)

// fileParams is a file request's BODY for data.
func fileParams(t testing.TB, op string, data []byte, off int64) []byte {
	t.Helper()
	p := core.ILinkFileParams{Op: op, Room: tRoom, Msg: tMsg, SHA384: core.HashHex(data), Offset: off}
	if op == core.ILinkPut {
		p.Total = int64(len(data))
	}
	b, err := p.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// fileReq sends one file request: a get at off, or a put of chunk at off.
func (c *ilinkTC) fileReq(t testing.TB, ts *ilinkTS, op string, data []byte, off int64, chunk []byte) ilinkResp {
	t.Helper()
	params := fileParams(t, op, data, off)
	env, enc := c.seal(t, c.auth(ts, core.ILinkFile, params, chunk), params, chunk)
	return c.post(t, ts, core.ILinkFile, env, enc, op)
}

func randBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

// A requester made from core's link code alone says hello, pulls, joins,
// and puts and gets a file in 1 MiB requests through the server, under a
// prefix an ingress keeps; every answer is signed and bound to its
// request.
//
// Requirements: N1; T2; PROTOCOL 11
func TestILinkTestClientPullsJoinsAndMovesFilesThroughTheServer(t *testing.T) {
	f := newILinkFake()
	ts := startILink(t, f, "/hub/a2p2")
	c := newILinkTC()
	f.member(c.key.Public())

	h := c.hello(t, ts)
	if !h.signed || h.status != http.StatusOK || h.auth.Key != core.ILinkKey(ts.id.Key.Public()) || h.auth.Aud != "" {
		t.Fatalf("hello: %+v", h)
	}
	if _, err := core.ParseILinkHelloAnswer(h.body); err != nil {
		t.Fatalf("hello answer %q: %v", h.body, err)
	}

	p := c.pull(t, ts)
	var pr node.PullResponse
	if !p.signed || p.status != http.StatusOK || p.auth.Aud != c.node || json.Unmarshal(p.body, &pr) != nil || !pr.Same {
		t.Fatalf("pull: %+v %q", p, p.body)
	}

	j := newILinkTC()
	jb := []byte(`{"v":3,"op":"open"}`)
	env, enc := j.seal(t, j.auth(ts, core.ILinkJoin, jb, nil), jb, nil)
	if r := j.post(t, ts, core.ILinkJoin, env, enc, ""); !r.signed || r.status != http.StatusOK || string(r.body) != `{"state":"pending"}` {
		t.Fatalf("join: %+v %q", r, r.body)
	}

	data := randBytes(core.ILinkChunkMax + core.ILinkChunkMax/2)
	for off := int64(0); off < int64(len(data)); {
		end := min(off+core.ILinkChunkMax, int64(len(data)))
		r := c.fileReq(t, ts, core.ILinkPut, data, off, data[off:end])
		var a struct{ Have int64 }
		if !r.signed || r.status != http.StatusOK || json.Unmarshal(r.body, &a) != nil || a.Have != end {
			t.Fatalf("put at %d: %+v %q", off, r, r.body)
		}
		off = end
	}
	f.mu.Lock()
	same := bytes.Equal(f.got, data)
	f.mu.Unlock()
	if !same {
		t.Fatal("the file put is not the file received")
	}

	f.mu.Lock()
	f.file = data
	f.mu.Unlock()
	var got []byte
	for off := int64(0); off < int64(len(data)); {
		r := c.fileReq(t, ts, core.ILinkGet, data, off, nil)
		if !r.signed || r.status != http.StatusPartialContent || len(r.chunk) == 0 {
			t.Fatalf("get at %d: %+v", off, r)
		}
		got = append(got, r.chunk...)
		off += int64(len(r.chunk))
	}
	if !bytes.Equal(got, data) {
		t.Fatal("the file got is not the file served")
	}
	small := randBytes(100)
	f.mu.Lock()
	f.file = small
	f.mu.Unlock()
	if r := c.fileReq(t, ts, core.ILinkGet, small, 0, nil); r.status != http.StatusOK || !bytes.Equal(r.chunk, small) {
		t.Fatalf("whole file: %+v", r)
	}
	if r := c.fileReq(t, ts, core.ILinkGet, randBytes(10), 0, nil); !r.signed || r.status != 404 || string(r.body) != `{"error":"not_held"}` {
		t.Fatalf("not held: %+v %q", r, r.body)
	}
}

// postRaw sends env to path with the headers given and reads the answer.
func postRaw(t testing.TB, c *ilinkTC, ts *ilinkTS, method, path string, env []byte, hdr map[string]string) (int, []byte) {
	t.Helper()
	req, _ := http.NewRequest(method, "http://"+ts.addr+path, bytes.NewReader(env))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

// Every stage of the server's order answers with the status, the code and
// the signedness of PROTOCOL 11.11, and nothing before step 8 is signed.
//
// Requirements: T2; PROTOCOL 11.11
func TestILinkEveryStageAnswersWithItsStatusCodeAndSignedness(t *testing.T) {
	f := newILinkFake()
	ts := startILink(t, f, "")
	c := newILinkTC()
	f.member(c.key.Public())
	body := pullBody(t)
	unsignedIs := func(name string, st int, b []byte, wantSt int, code string) {
		t.Helper()
		var e struct{ Error string }
		if st != wantSt || json.Unmarshal(b, &e) != nil || e.Error != code || bytes.HasPrefix(b, []byte(`{"auth"`)) {
			t.Errorf("%s: %d %q, want unsigned %d %s", name, st, b, wantSt, code)
		}
	}
	check := func(t *testing.T, name string, r ilinkResp, st int, code string, signed bool) {
		t.Helper()
		if r.closed || r.status != st || r.code != code || r.signed != signed {
			t.Errorf("%s: %+v, want %d %q signed %v", name, r, st, code, signed)
		}
	}
	env, _ := c.seal(t, c.auth(ts, core.ILinkPull, body, nil), body, nil)

	// Step 1.
	st, b := postRaw(t, c, ts, http.MethodPost, "/l/v3/nope", env, nil)
	unsignedIs("unknown route", st, b, 404, "not_found")
	for _, p := range []string{"/l/v3/pull?x=1", "/a//l/v3/pull", "/a/../l/v3/pull", "/a%2Fb/l/v3/pull", "/l/v3/pull/", "/xl/v3/pull"} {
		st, b = postRaw(t, c, ts, http.MethodPost, p, env, nil)
		unsignedIs(p, st, b, 404, "not_found")
	}
	st, b = postRaw(t, c, ts, http.MethodGet, "/l/v3/pull", nil, nil)
	unsignedIs("GET", st, b, 405, "bad_request")
	st, b = postRaw(t, c, ts, http.MethodPost, "/l/v3/pull", env, map[string]string{"Content-Encoding": "gzip"})
	unsignedIs("content coding", st, b, 400, "bad_request")
	conn := rawRequest(t, ts.addr, "/l/v3/pull", int(core.ILinkEntityMax(core.ILinkPull, false))+1, nil)
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ = io.ReadAll(resp.Body)
	conn.Close()
	unsignedIs("declared length", resp.StatusCode, b, 413, "too_large")

	// Step 2.
	st, b = postRaw(t, c, ts, http.MethodPost, "/l/v3/pull", []byte(`{"auth":{"v":3}}`), nil)
	unsignedIs("envelope", st, b, 400, "bad_request")
	st, b = postRaw(t, c, ts, http.MethodPost, "/l/v3/join", env, nil)
	unsignedIs("r not the route", st, b, 400, "bad_request")

	// Step 3.
	a := c.auth(ts, core.ILinkPull, body, nil)
	a.Aud = newTestKey().NodeID()
	e, enc := c.seal(t, a, body, nil)
	check(t, "audience", c.post(t, ts, core.ILinkPull, e, enc, ""), 401, "wrong_audience", false)
	a = c.auth(ts, core.ILinkPull, body, nil)
	a.Run = strings.Repeat("0", 32)
	e, enc = c.seal(t, a, body, nil)
	check(t, "run", c.post(t, ts, core.ILinkPull, e, enc, ""), 401, "stale_run", false)
	a = c.auth(ts, core.ILinkPull, body, nil)
	a.Time = core.ILinkTime(time.Now().Add(200 * time.Second))
	e, enc = c.seal(t, a, body, nil)
	check(t, "time", c.post(t, ts, core.ILinkPull, e, enc, ""), 401, "clock_skew", false)

	// Step 4.
	s := newILinkTC()
	e, enc = s.seal(t, s.auth(ts, core.ILinkPull, body, nil), body, nil)
	check(t, "no key", s.post(t, ts, core.ILinkPull, e, enc, ""), 401, "unknown_key", false)

	// Step 5.
	e, enc = c.seal(t, c.auth(ts, core.ILinkPull, body, nil), body, nil)
	check(t, "first", c.post(t, ts, core.ILinkPull, e, enc, ""), 200, "", true)
	check(t, "again", c.post(t, ts, core.ILinkPull, e, enc, ""), 401, "replay", false)

	// Step 7.
	a = c.auth(ts, core.ILinkPull, body, nil)
	enc, _ = a.Encode()
	sig, _ := core.SignILinkRequest(newTestKey(), enc)
	var buf bytes.Buffer
	_ = core.WriteILinkEnvelope(&buf, enc, sig, body, nil)
	check(t, "signature", c.post(t, ts, core.ILinkPull, buf.Bytes(), enc, ""), 401, "bad_signature", false)

	// Step 9.
	a = c.auth(ts, core.ILinkPull, body, nil)
	a.BodyHash = core.ILinkHash([]byte(`{}`))
	e, enc = c.seal(t, a, body, nil)
	check(t, "body hash", c.post(t, ts, core.ILinkPull, e, enc, ""), 400, "bad_hash", true)
	big := []byte(`{"x":"` + strings.Repeat("a", 4<<20) + `"}`)
	e, enc = c.seal(t, c.auth(ts, core.ILinkPull, big, nil), big, nil)
	check(t, "body too large", c.post(t, ts, core.ILinkPull, e, enc, ""), 413, "too_large", true)
	odd := []byte(`{"v":3}`)
	e, enc = c.seal(t, c.auth(ts, core.ILinkPull, odd, nil), odd, nil)
	if r := c.post(t, ts, core.ILinkPull, e, enc, ""); r.status != 400 || !r.signed {
		t.Errorf("body not a pull: %+v", r)
	}

	// Step 10: the route's own refusal, signed, its wait in ra.
	f.mu.Lock()
	f.pullErr = &node.PullError{Status: 429, Code: node.CodeRateLimited, RetryAfter: 3 * time.Second}
	f.mu.Unlock()
	r := c.pull(t, ts)
	check(t, "route", r, 429, "rate_limited", true)
	if r.auth.RetryAfter != 3 {
		t.Errorf("route ra %d", r.auth.RetryAfter)
	}
	if n := f.pulls.Load(); n != 2 {
		t.Errorf("%d pulls dispatched, want 2", n)
	}

	// Step 6, step 8 and step 9's slots each need a server of their own.
	t.Run("step6", func(t *testing.T) {
		setVar(t, &ilinkMemberBurst, 1.0)
		setVar(t, &ilinkMemberRate, 0.001)
		setVar(t, &ilinkStrangerBurst, 1.0)
		setVar(t, &ilinkStrangerRate, 0.001)
		f := newILinkFake()
		ts := startILink(t, f, "")
		m := newILinkTC()
		f.member(m.key.Public())
		check(t, "member", m.pull(t, ts), 200, "", true)
		check(t, "member again", m.pull(t, ts), 429, "rate_limited", false)
		s := newILinkTC()
		s.withKey = true
		check(t, "stranger", s.pull(t, ts), 200, "", true)
		check(t, "stranger again", s.pull(t, ts), 503, "unavailable", false)
	})
	t.Run("step8", func(t *testing.T) {
		clock := &tclock{}
		ts := startILinkAs(t, &Identity{Key: newTestKey()}, f, "", clock, func(s *ILinkServer) {
			s.verified = func() { clock.step(300 * time.Second) } // stale by the claim
		})
		check(t, "stale at the claim", c.pull(t, ts), 401, "replay", true)
	})
	t.Run("step8full", func(t *testing.T) {
		setVar(t, &ilinkNoncePerMember, 0)
		ts := startILink(t, f, "")
		r := c.pull(t, ts)
		check(t, "nonces full", r, 503, "unavailable", true)
		if r.auth.RetryAfter < 1 {
			t.Errorf("ra %d", r.auth.RetryAfter)
		}
	})
	t.Run("step9slots", func(t *testing.T) {
		setVar(t, &ilinkBodySlots, 0)
		ts := startILink(t, f, "")
		r := c.pull(t, ts)
		check(t, "body slots", r, 503, "unavailable", true)
		if r.auth.RetryAfter < 1 {
			t.Errorf("ra %d", r.auth.RetryAfter)
		}
	})
}

// Two or more copies of one valid request released together: exactly one
// is dispatched; every other is refused replay, signed or not.
//
// Requirements: T2; PROTOCOL 11.5
func TestILinkConcurrentReplayOneDispatch(t *testing.T) {
	f := newILinkFake()
	ts := startILink(t, f, "")
	c := newILinkTC()
	f.member(c.key.Public())
	for round := 0; round < 5; round++ {
		body := pullBody(t)
		env, enc := c.seal(t, c.auth(ts, core.ILinkPull, body, nil), body, nil)
		const copies = 8
		var wg sync.WaitGroup
		var ok, replay atomic.Int64
		start := make(chan struct{})
		for range copies {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				r := c.post(t, ts, core.ILinkPull, env, enc, "")
				switch {
				case r.status == 200:
					ok.Add(1)
				case r.status == 401 && r.code == "replay":
					replay.Add(1)
				default:
					t.Errorf("copy answered %+v", r)
				}
			}()
		}
		close(start)
		wg.Wait()
		if ok.Load() != 1 || replay.Load() != copies-1 {
			t.Fatalf("round %d: %d dispatched, %d replay", round, ok.Load(), replay.Load())
		}
	}
	if n := f.pulls.Load(); n != 5 {
		t.Fatalf("%d pulls dispatched, want 5", n)
	}
}

// A stranger's request, claimed in the strangers' cache, replayed after
// the stranger became a member, is refused: the claim covers both caches.
//
// Requirements: T2; PROTOCOL 11.5
func TestILinkReplayAfterBecomingMemberRefused(t *testing.T) {
	f := newILinkFake()
	ts := startILink(t, f, "")
	c := newILinkTC()
	c.withKey = true
	body := pullBody(t)
	env, enc := c.seal(t, c.auth(ts, core.ILinkPull, body, nil), body, nil)
	if r := c.post(t, ts, core.ILinkPull, env, enc, ""); r.status != 200 {
		t.Fatalf("as a stranger: %+v", r)
	}
	f.member(c.key.Public())
	if r := c.post(t, ts, core.ILinkPull, env, enc, ""); r.status != 401 || r.code != "replay" {
		t.Fatalf("replayed as a member: %+v", r)
	}
	if m, s := ts.s.nonces.size(); m != 0 || s != 1 || f.pulls.Load() != 1 {
		t.Fatalf("caches %d %d, pulls %d", m, s, f.pulls.Load())
	}
}

// The acceptance clock never goes back: once a request's time has passed
// out of the window its nonce is dropped, and stepping the wall clock
// back does not make the same request fresh again.
//
// Requirements: T2; PROTOCOL 11.5
func TestILinkBackwardClockStepReopensNothing(t *testing.T) {
	f := newILinkFake()
	ts := startILink(t, f, "")
	c := newILinkTC()
	f.member(c.key.Public())
	body := pullBody(t)
	env, enc := c.seal(t, c.auth(ts, core.ILinkPull, body, nil), body, nil)
	if r := c.post(t, ts, core.ILinkPull, env, enc, ""); r.status != 200 {
		t.Fatalf("first: %+v", r)
	}
	ts.clock.step(121 * time.Second)
	if r := c.post(t, ts, core.ILinkPull, env, enc, ""); r.status != 401 || r.code != "clock_skew" {
		t.Fatalf("after the window: %+v", r)
	}
	if m, _ := ts.s.nonces.size(); m != 0 {
		t.Fatalf("%d nonces kept past the window", m)
	}
	ts.clock.set(0) // the wall clock steps back 121 s
	if r := c.post(t, ts, core.ILinkPull, env, enc, ""); r.status != 401 || r.code != "clock_skew" {
		t.Fatalf("after the clock went back: %+v", r)
	}
	if f.pulls.Load() != 1 {
		t.Fatalf("%d pulls dispatched", f.pulls.Load())
	}
}

// headLen is the length of env's head, up to BODY's first byte.
func headLen(env []byte) int {
	return bytes.Index(env, []byte(`","body":`)) + len(`","body":`)
}

// A verified request whose body stalls holds a body slot, not a verifier
// or a header admission, and gives the slot back at the body deadline.
//
// Requirements: N1; PROTOCOL 11.6
func TestILinkStalledBodyHoldsBodySlotNotVerifier(t *testing.T) {
	setVar(t, &ilinkBodyTimeout, 300*time.Millisecond)
	f := newILinkFake()
	ts := startILink(t, f, "")
	c := newILinkTC()
	f.member(c.key.Public())
	body := pullBody(t)
	env, _ := c.seal(t, c.auth(ts, core.ILinkPull, body, nil), body, nil)
	conn := rawRequest(t, ts.addr, "/l/v3/pull", len(env), env[:headLen(env)+5])
	defer conn.Close()
	waitFor(t, "a body slot taken", func() bool { n, _ := ts.s.slots.inUse(); return n == 1 })
	if len(ts.s.gate.sem) != 0 || len(ts.s.head) != 0 {
		t.Fatalf("stalled body holds verifiers %d, admissions %d", len(ts.s.gate.sem), len(ts.s.head))
	}
	waitFor(t, "the slot given back", func() bool { n, b := ts.s.slots.inUse(); return n == 0 && b == 0 })
	if r := c.pull(t, ts); r.status != 200 {
		t.Fatalf("next pull: %+v", r)
	}
}

// A request cut short in its body keeps its nonce claimed: the same
// request sent again whole is a replay, and nothing was dispatched.
//
// Requirements: T2; PROTOCOL 11.5
func TestILinkTruncatedBodyKeepsNonce(t *testing.T) {
	f := newILinkFake()
	ts := startILink(t, f, "")
	c := newILinkTC()
	f.member(c.key.Public())
	body := pullBody(t)
	env, enc := c.seal(t, c.auth(ts, core.ILinkPull, body, nil), body, nil)
	conn := rawRequest(t, ts.addr, "/l/v3/pull", len(env), env[:headLen(env)+5])
	waitFor(t, "the claim", func() bool { m, _ := ts.s.nonces.size(); return m == 1 })
	conn.Close()
	waitFor(t, "the slot given back", func() bool { n, _ := ts.s.slots.inUse(); return n == 0 })
	if r := c.post(t, ts, core.ILinkPull, env, enc, ""); r.status != 401 || r.code != "replay" {
		t.Fatalf("whole copy: %+v", r)
	}
	if f.pulls.Load() != 0 {
		t.Fatal("a cut request was dispatched")
	}
}

// A flood of requests that fail before verification spends the
// early-failure budget, after which such requests are closed unanswered;
// a first-time joiner, a stranger, is still verified and answered.
//
// Requirements: T3; PROTOCOL 11.6
func TestILinkEarlyFailuresDoNotStarveJoin(t *testing.T) {
	setVar(t, &ilinkEarlyBurst, 8.0)
	setVar(t, &ilinkEarlyRate, 0.001)
	f := newILinkFake()
	ts := startILink(t, f, "")
	x := newILinkTC()
	x.withKey = true
	body := pullBody(t)
	answered, closed := 0, 0
	for range 30 {
		a := x.auth(ts, core.ILinkPull, body, nil)
		a.Aud = x.node
		env, enc := x.seal(t, a, body, nil)
		r := x.post(t, ts, core.ILinkPull, env, enc, "")
		switch {
		case r.closed:
			closed++
		case r.status == 401 && r.code == "wrong_audience":
			answered++
		default:
			t.Fatalf("flood answered %+v", r)
		}
	}
	if answered != 8 || closed != 22 {
		t.Fatalf("%d answered, %d closed", answered, closed)
	}
	j := newILinkTC()
	jb := []byte(`{"v":3,"op":"open"}`)
	env, enc := j.seal(t, j.auth(ts, core.ILinkJoin, jb, nil), jb, nil)
	if r := j.post(t, ts, core.ILinkJoin, env, enc, ""); r.status != 200 || !r.signed || f.joins.Load() != 1 {
		t.Fatalf("join after the flood: %+v", r)
	}
}

// A node that some log names but that is a member of no room now (a
// former member) verifies with its key but is in the strangers' class:
// it spends the stranger budget and gets no member bucket; a node that
// leaves the member set loses its bucket.
//
// Requirements: T1; PROTOCOL 11.6
func TestILinkFormerMemberClassedStranger(t *testing.T) {
	setVar(t, &ilinkStrangerBurst, 1.0)
	setVar(t, &ilinkStrangerRate, 0.001)
	f := newILinkFake()
	ts := startILink(t, f, "")
	c := newILinkTC()
	f.former(c.key.Public())
	if r := c.pull(t, ts); r.status != 200 {
		t.Fatalf("former member's first pull: %+v", r)
	}
	if r := c.pull(t, ts); r.status != 503 || r.signed {
		t.Fatalf("former member's second pull, stranger budget empty: %+v", r)
	}
	if n := ts.s.members.size(); n != 0 {
		t.Fatalf("a former member has %d member buckets", n)
	}
	if _, s := ts.s.nonces.size(); s != 1 {
		t.Fatalf("former member's nonce not in the strangers' cache")
	}
	f.member(c.key.Public())
	if r := c.pull(t, ts); r.status != 200 || ts.s.members.size() != 1 {
		t.Fatalf("as a member again: %+v", r)
	}

	member := map[string]bool{"a": true, "b": true}
	mb := newMemberBuckets(time.Now, func(n string) bool { return member[n] })
	mb.sweepAt = 1
	mb.take("a")
	member["a"] = false
	mb.take("b")
	if mb.size() != 1 {
		t.Fatalf("a node out of the member set kept its bucket: %d", mb.size())
	}
}

// Past the connection cap a new connection is closed at once; past the
// header admission a request is refused 503 unsigned, and its connection
// closed.
//
// Requirements: N1; PROTOCOL 11.6
func TestILinkConnectionAndHeaderAdmission(t *testing.T) {
	setVar(t, &ilinkMaxConns, 2)
	setVar(t, &ilinkHeadAdmission, 1)
	f := newILinkFake()
	ts := startILink(t, f, "")
	a := rawRequest(t, ts.addr, "/l/v3/pull", 7000, []byte(`{"auth":`))
	defer a.Close()
	waitFor(t, "the admission held", func() bool { return len(ts.s.head) == 1 })
	b := rawRequest(t, ts.addr, "/l/v3/pull", 2, []byte(`{}`))
	defer b.Close()
	resp, err := http.ReadResponse(bufio.NewReader(b), nil)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 503 || !strings.Contains(string(got), `"unavailable"`) {
		t.Fatalf("past the admission: %d %q", resp.StatusCode, got)
	}
	// The refused connection is closed; an idle one takes its place.
	waitFor(t, "the refused connection closed", func() bool { return ts.s.conns.open.Load() == 1 })
	d, err := net.Dial("tcp", ts.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	waitFor(t, "the cap reached", func() bool { return ts.s.conns.open.Load() == 2 })
	c, err := net.Dial("tcp", ts.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, _ = c.Write([]byte("POST /l/v3/pull HTTP/1.1\r\nHost: x\r\nContent-Length: 2\r\n\r\n{}"))
	if n, err := c.Read(make([]byte, 1)); n != 0 || err == nil {
		t.Fatalf("a third connection was served: %d %v", n, err)
	}
}

// A refusal sent before a request's body was read closes the connection
// at once: the server neither waits for nor reads the rest of the body,
// and the connection's place is given back.
//
// Requirements: N1; PROTOCOL 11.6
func TestILinkRefusalWithUnreadBodyClosesTheConnection(t *testing.T) {
	setVar(t, &ilinkHeadAdmission, 1)
	f := newILinkFake()
	ts := startILink(t, f, "")
	a := rawRequest(t, ts.addr, "/l/v3/pull", 7000, []byte(`{"auth":`))
	defer a.Close()
	waitFor(t, "the admission held", func() bool { return len(ts.s.head) == 1 })
	b := rawRequest(t, ts.addr, "/l/v3/pull", 7000, []byte(`{"auth":{`))
	defer b.Close()
	_ = b.SetReadDeadline(time.Now().Add(3 * time.Second))
	br := bufio.NewReader(b)
	resp, err := http.ReadResponse(br, nil)
	if err != nil || resp.StatusCode != 503 {
		t.Fatalf("refusal: %v %v", resp, err)
	}
	_, _ = io.ReadAll(resp.Body)
	if _, err := br.ReadByte(); err != io.EOF {
		t.Fatalf("the connection stayed open with its body unread: %v", err)
	}
}

// A fetch whose permission ended while its chunk was read is refused
// not_held, signed; the chunk is never sent.
//
// Requirements: T1; PROTOCOL 11.8
func TestILinkFetchRevokedBeforeTheWriteIsRefused(t *testing.T) {
	f := newILinkFake()
	ts := startILink(t, f, "")
	c := newILinkTC()
	f.member(c.key.Public())
	data := randBytes(3000)
	f.mu.Lock()
	f.file, f.revoked = data, true
	f.mu.Unlock()
	r := c.fileReq(t, ts, core.ILinkGet, data, 0, nil)
	if r.status != 404 || !r.signed || r.code != "not_held" || len(r.chunk) != 0 {
		t.Fatalf("revoked fetch: %+v", r)
	}
}

// A request with a content coding other than identity is refused 400
// before AUTH is read; nothing is verified.
//
// Requirements: T2; PROTOCOL 11.3
func TestILinkContentEncodingRefused(t *testing.T) {
	f := newILinkFake()
	ts := startILink(t, f, "")
	c := newILinkTC()
	f.member(c.key.Public())
	body := pullBody(t)
	env, _ := c.seal(t, c.auth(ts, core.ILinkPull, body, nil), body, nil)
	for _, ce := range []string{"gzip", "br", "identity, gzip"} {
		st, b := postRaw(t, c, ts, http.MethodPost, "/l/v3/pull", env, map[string]string{"Content-Encoding": ce})
		if st != 400 || !strings.Contains(string(b), "bad_request") {
			t.Fatalf("%s: %d %q", ce, st, b)
		}
	}
	if st, _ := postRaw(t, c, ts, http.MethodPost, "/l/v3/pull", env, map[string]string{"Content-Encoding": "identity"}); st != 200 {
		t.Fatalf("identity: %d", st)
	}
	if ts.s.verifies.Load() != 1 {
		t.Fatalf("%d verifications", ts.s.verifies.Load())
	}
}

// A BODY changed after its AUTH was signed is refused bad_hash, signed,
// and never reaches the node.
//
// Requirements: T2; PROTOCOL 11.5
func TestILinkRequestForgedBodyRefused(t *testing.T) {
	f := newILinkFake()
	ts := startILink(t, f, "")
	c := newILinkTC()
	f.member(c.key.Public())
	body := pullBody(t)
	_, enc := c.seal(t, c.auth(ts, core.ILinkPull, body, nil), body, nil)
	sig, _ := core.SignILinkRequest(c.key, enc)
	forged := bytes.Replace(body, []byte(tRoom), []byte("r_"+strings.Repeat("9", 32)), 1)
	var buf bytes.Buffer
	_ = core.WriteILinkEnvelope(&buf, enc, sig, forged, nil)
	if r := c.post(t, ts, core.ILinkPull, buf.Bytes(), enc, ""); r.status != 400 || r.code != "bad_hash" || !r.signed {
		t.Fatalf("forged body: %+v", r)
	}
	if f.pulls.Load() != 0 {
		t.Fatal("a forged body was dispatched")
	}
}

// A file chunk changed on the way is refused bad_hash and never stored.
//
// Requirements: T2; PROTOCOL 11.8
func TestILinkRequestForgedChunkRefusedNotStored(t *testing.T) {
	f := newILinkFake()
	ts := startILink(t, f, "")
	c := newILinkTC()
	f.member(c.key.Public())
	data := randBytes(1000)
	params := fileParams(t, core.ILinkPut, data, 0)
	_, enc := c.seal(t, c.auth(ts, core.ILinkFile, params, data), params, data)
	sig, _ := core.SignILinkRequest(c.key, enc)
	changed := bytes.Clone(data)
	changed[500] ^= 1
	var buf bytes.Buffer
	_ = core.WriteILinkEnvelope(&buf, enc, sig, params, changed)
	if r := c.post(t, ts, core.ILinkFile, buf.Bytes(), enc, core.ILinkPut); r.status != 400 || r.code != "bad_hash" || !r.signed {
		t.Fatalf("changed chunk: %+v", r)
	}
	f.mu.Lock()
	got := f.got
	f.mu.Unlock()
	if f.puts.Load() != 0 || got != nil {
		t.Fatal("a changed chunk was stored")
	}
}

// A request for another machine is refused before verification.
//
// Requirements: T2; PROTOCOL 11.5
func TestILinkRequestWrongAudienceRefused(t *testing.T) {
	f := newILinkFake()
	ts := startILink(t, f, "")
	other := startILink(t, f, "")
	c := newILinkTC()
	f.member(c.key.Public())
	body := pullBody(t)
	env, enc := c.seal(t, c.auth(other, core.ILinkPull, body, nil), body, nil)
	if r := c.post(t, ts, core.ILinkPull, env, enc, ""); r.status != 401 || r.code != "wrong_audience" || r.signed {
		t.Fatalf("other audience: %+v", r)
	}
	if ts.s.verifies.Load() != 0 || f.pulls.Load() != 0 {
		t.Fatal("verified or dispatched")
	}
}

// A request sent again is refused replay; the node saw one.
//
// Requirements: T2; PROTOCOL 11.5
func TestILinkRequestReplayedNonceRefused(t *testing.T) {
	f := newILinkFake()
	ts := startILink(t, f, "")
	c := newILinkTC()
	f.member(c.key.Public())
	body := pullBody(t)
	env, enc := c.seal(t, c.auth(ts, core.ILinkPull, body, nil), body, nil)
	if r := c.post(t, ts, core.ILinkPull, env, enc, ""); r.status != 200 {
		t.Fatal(r)
	}
	for range 3 {
		if r := c.post(t, ts, core.ILinkPull, env, enc, ""); r.status != 401 || r.code != "replay" {
			t.Fatalf("replay: %+v", r)
		}
	}
	if f.pulls.Load() != 1 || ts.s.verifies.Load() != 1 {
		t.Fatalf("pulls %d, verifications %d", f.pulls.Load(), ts.s.verifies.Load())
	}
}

// A request signed with a clock 100 s ahead, captured and replayed after
// the server restarted, is refused stale_run though its time is fresh.
//
// Requirements: T2; PROTOCOL 11.5
func TestILinkRequestStaleRunRefusedAfterRestart(t *testing.T) {
	f := newILinkFake()
	id := &Identity{Key: newTestKey()}
	ts := startILinkAs(t, id, f, "", &tclock{}, nil)
	c := newILinkTC()
	f.member(c.key.Public())
	body := pullBody(t)
	a := c.auth(ts, core.ILinkPull, body, nil)
	a.Time = core.ILinkTime(time.Now().Add(100 * time.Second))
	env, enc := c.seal(t, a, body, nil)
	ts.stop()
	again := startILinkAs(t, id, f, "", &tclock{}, nil)
	if r := c.post(t, again, core.ILinkPull, env, enc, ""); r.status != 401 || r.code != "stale_run" || r.signed {
		t.Fatalf("captured request after a restart: %+v", r)
	}
	if again.s.verifies.Load() != 0 {
		t.Fatal("verified")
	}
}

// A time outside the window gets an unsigned clock_skew hint, before any
// verification.
//
// Requirements: T2; PROTOCOL 11.7
func TestILinkRequestSkewHintUnsigned(t *testing.T) {
	f := newILinkFake()
	ts := startILink(t, f, "")
	c := newILinkTC()
	f.member(c.key.Public())
	body := pullBody(t)
	for _, d := range []time.Duration{-121 * time.Second, 121 * time.Second, -time.Hour} {
		a := c.auth(ts, core.ILinkPull, body, nil)
		a.Time = core.ILinkTime(time.Now().Add(d))
		env, enc := c.seal(t, a, body, nil)
		if r := c.post(t, ts, core.ILinkPull, env, enc, ""); r.status != 401 || r.code != "clock_skew" || r.signed {
			t.Fatalf("%v: %+v", d, r)
		}
	}
	if ts.s.verifies.Load() != 0 {
		t.Fatal("verified")
	}
}

// watchBody is a request body that records whether a byte past the
// envelope's head was taken before the signature verified.
type watchBody struct {
	r        *bytes.Reader
	head     int
	given    int
	verified *atomic.Bool
	early    bool
}

func (w *watchBody) Read(p []byte) (int, error) {
	n, err := w.r.Read(p)
	w.given += n
	if w.given > w.head && !w.verified.Load() {
		w.early = true
	}
	return n, err
}

// The server takes no byte of BODY, or of a file upload's CHUNK, from the
// connection before the signature verifies; a request that fails
// verification costs its head only.
//
// Requirements: T2; PROTOCOL 11.5
func TestILinkNoBodyReadBeforeSignature(t *testing.T) {
	f := newILinkFake()
	id := &Identity{Key: newTestKey()}
	clock := &tclock{}
	s := newILinkServer(id, f, strings.Repeat("1", 32), clock.now)
	var verified atomic.Bool
	s.verified = func() { verified.Store(true) }
	ts := &ilinkTS{s: s, id: id, f: f, clock: clock}
	c := newILinkTC()
	f.member(c.key.Public())
	data := randBytes(5000)
	params := fileParams(t, core.ILinkPut, data, 0)
	for _, x := range []struct {
		route       string
		body, chunk []byte
		op          string
	}{
		{core.ILinkPull, pullBody(t), nil, ""},
		{core.ILinkFile, params, data, core.ILinkPut},
	} {
		for _, good := range []bool{false, true} {
			verified.Store(false)
			a := c.auth(ts, x.route, x.body, x.chunk)
			env, enc := c.seal(t, a, x.body, x.chunk)
			if !good {
				sig, _ := core.SignILinkRequest(newTestKey(), enc)
				var buf bytes.Buffer
				_ = core.WriteILinkEnvelope(&buf, enc, sig, x.body, x.chunk)
				env = buf.Bytes()
			}
			wb := &watchBody{r: bytes.NewReader(env), head: headLen(env), verified: &verified}
			req := httptest.NewRequest(http.MethodPost, "/l/v3/"+x.route, wb)
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, req)
			if wb.early {
				t.Fatalf("%s: a byte of BODY was taken before verification", x.route)
			}
			if !good && (rec.Code != 401 || wb.given != wb.head) {
				t.Fatalf("%s: forged: %d, took %d of a %d-byte head", x.route, rec.Code, wb.given, wb.head)
			}
			if good {
				r := readILinkResp(t, ts, x.route, rec.Code, rec.Body.Bytes(), enc, x.op)
				if r.status != 200 || !r.signed {
					t.Fatalf("%s: %+v", x.route, r)
				}
			}
		}
	}
}

// A pull from a node no log here names, without `key`, is refused
// unknown_key and costs no verification.
//
// Requirements: T2; PROTOCOL 11.5
func TestILinkUnknownNodeNotVerified(t *testing.T) {
	f := newILinkFake()
	ts := startILink(t, f, "")
	c := newILinkTC()
	for range 5 {
		if r := c.pull(t, ts); r.status != 401 || r.code != "unknown_key" || r.signed {
			t.Fatalf("unknown node: %+v", r)
		}
	}
	if ts.s.verifies.Load() != 0 {
		t.Fatalf("%d verifications", ts.s.verifies.Load())
	}
	c.withKey = true
	if r := c.pull(t, ts); r.status != 200 {
		t.Fatalf("with key: %+v", r)
	}
}

// hello is answered signed without any verification or nonce kept, within
// its own budget: the 33rd in a burst is refused 503 unsigned.
//
// Requirements: T2; PROTOCOL 11.6
func TestILinkHelloUnverifiedAndBudgeted(t *testing.T) {
	setVar(t, &ilinkHelloRate, 0.001)
	f := newILinkFake()
	ts := startILink(t, f, "")
	c := newILinkTC()
	for i := range 32 {
		if r := c.hello(t, ts); r.status != 200 || !r.signed {
			t.Fatalf("hello %d: %+v", i, r)
		}
	}
	if r := c.hello(t, ts); r.status != 503 || r.signed || r.code != "unavailable" {
		t.Fatalf("33rd hello: %+v", r)
	}
	if m, s := ts.s.nonces.size(); m+s != 0 || ts.s.verifies.Load() != 0 {
		t.Fatalf("nonces %d %d, verifications %d", m, s, ts.s.verifies.Load())
	}
}

// Failed verifications drain the failure budget; strangers are then
// refused before verification, and a member still pulls. At the shipped
// burst, stranger traffic alone empties it: the failure burst is below
// the stranger verification burst.
//
// Requirements: N1; PROTOCOL 11.6
func TestILinkStrangerFloodSparesMembers(t *testing.T) {
	if ilinkFailBurst >= ilinkStrangerBurst {
		t.Fatalf("failure burst %v cannot be emptied by strangers alone (burst %v)", ilinkFailBurst, ilinkStrangerBurst)
	}
	setVar(t, &ilinkFailRate, 0.001)
	setVar(t, &ilinkStrangerRate, 0.001)
	f := newILinkFake()
	ts := startILink(t, f, "")
	body := pullBody(t)
	forge := func(x *ilinkTC) ilinkResp {
		a := x.auth(ts, core.ILinkPull, body, nil)
		enc, _ := a.Encode()
		sig, _ := core.SignILinkRequest(newTestKey(), enc)
		var buf bytes.Buffer
		_ = core.WriteILinkEnvelope(&buf, enc, sig, body, nil)
		return x.post(t, ts, core.ILinkPull, buf.Bytes(), enc, "")
	}
	x := newILinkTC()
	x.withKey = true
	for range int(ilinkFailBurst) {
		if r := forge(x); r.code != "bad_signature" {
			t.Fatalf("forged: %+v", r)
		}
	}
	before := ts.s.verifies.Load()
	for range 3 {
		if r := forge(x); r.status != 503 || r.signed {
			t.Fatalf("stranger after the failures: %+v", r)
		}
	}
	honest := newILinkTC()
	honest.withKey = true
	if r := honest.pull(t, ts); r.status != 503 {
		t.Fatalf("an honest stranger: %+v", r)
	}
	if ts.s.verifies.Load() != before {
		t.Fatal("strangers were verified after the failure budget emptied")
	}
	m := newILinkTC()
	f.member(m.key.Public())
	if r := m.pull(t, ts); r.status != 200 {
		t.Fatalf("member: %+v", r)
	}
}

// Forged requests that claim a member's node id cost at most that
// member's claimed budget of verifications, then 429 unsigned; their
// failures are not charged to the failure budget, so a stranger (a
// joiner) is still verified.
//
// Requirements: N1; PROTOCOL 11.6
func TestILinkMemberClaimFloodBounded(t *testing.T) {
	setVar(t, &ilinkMemberBurst, 5.0)
	setVar(t, &ilinkMemberRate, 0.001)
	setVar(t, &ilinkFailBurst, 2.0)
	setVar(t, &ilinkFailRate, 0.001)
	f := newILinkFake()
	ts := startILink(t, f, "")
	m := newILinkTC()
	f.member(m.key.Public())
	forger := newILinkTC()
	forger.node = m.node // claims the member
	refused := 0
	for range 20 {
		r := forger.pull(t, ts)
		switch {
		case r.status == 401 && r.code == "bad_signature":
		case r.status == 429 && !r.signed:
			refused++
		default:
			t.Fatalf("forged claim: %+v", r)
		}
	}
	if v := ts.s.verifies.Load(); v != 5 || refused != 15 {
		t.Fatalf("%d verifications, %d refused", v, refused)
	}
	if !ts.s.fail.full() {
		t.Fatal("forged member claims were charged to the failure budget")
	}
	j := newILinkTC()
	j.withKey = true
	if r := j.pull(t, ts); r.status != 200 {
		t.Fatalf("a stranger after forged member claims: %+v", r)
	}
}

// A full nonce cache refuses a new claim with a signed 503 and ra, and
// evicts nothing: a nonce claimed before is still refused.
//
// Requirements: T2; PROTOCOL 11.6
func TestILinkNonceCacheCapRefusesNotEvicts(t *testing.T) {
	setVar(t, &ilinkNonceStrangers, 2)
	f := newILinkFake()
	ts := startILink(t, f, "")
	c := newILinkTC()
	c.withKey = true
	body := pullBody(t)
	env, enc := c.seal(t, c.auth(ts, core.ILinkPull, body, nil), body, nil)
	if r := c.post(t, ts, core.ILinkPull, env, enc, ""); r.status != 200 {
		t.Fatal(r)
	}
	if r := c.pull(t, ts); r.status != 200 {
		t.Fatal(r)
	}
	r := c.pull(t, ts)
	if r.status != 503 || !r.signed || r.code != "unavailable" || r.auth.RetryAfter < 1 {
		t.Fatalf("cache full: %+v", r)
	}
	if r := c.post(t, ts, core.ILinkPull, env, enc, ""); r.status != 401 || r.code != "replay" {
		t.Fatalf("first nonce evicted: %+v", r)
	}
	if f.pulls.Load() != 2 {
		t.Fatalf("%d pulls", f.pulls.Load())
	}
}

// The join server is handed the key whose signature verified the
// request, and the one source "link".
//
// Requirements: T2; T3; PROTOCOL 11.9
func TestILinkJoinIdentityFromSignature(t *testing.T) {
	f := newILinkFake()
	ts := startILink(t, f, "")
	j := newILinkTC()
	jb := []byte(`{"v":3,"op":"open"}`)
	env, enc := j.seal(t, j.auth(ts, core.ILinkJoin, jb, nil), jb, nil)
	if r := j.post(t, ts, core.ILinkJoin, env, enc, ""); r.status != 200 {
		t.Fatal(r)
	}
	f.mu.Lock()
	key, src := f.joinKey, f.joinSrc
	f.mu.Unlock()
	if key == nil || !bytes.Equal(key.Bytes(), j.key.Public().Bytes()) || src != "link" {
		t.Fatalf("join server got %v from %q", key, src)
	}
	// Another key signing a join that names j's node: refused, never handed on.
	x := newILinkTC()
	a := j.auth(ts, core.ILinkJoin, jb, nil)
	enc, _ = a.Encode()
	sig, _ := core.SignILinkRequest(x.key, enc)
	var buf bytes.Buffer
	_ = core.WriteILinkEnvelope(&buf, enc, sig, jb, nil)
	if r := x.post(t, ts, core.ILinkJoin, buf.Bytes(), enc, ""); r.status != 401 || r.code != "bad_signature" {
		t.Fatalf("join signed by another key: %+v", r)
	}
	if f.joins.Load() != 1 {
		t.Fatalf("%d joins", f.joins.Load())
	}
}

// byteLn counts the bytes read and written on its connections.
type byteLn struct {
	net.Listener
	n *atomic.Int64
}

func (l byteLn) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return byteConn{c, l.n}, nil
}

type byteConn struct {
	net.Conn
	n *atomic.Int64
}

func (c byteConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.n.Add(int64(n))
	return n, err
}

func (c byteConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	c.n.Add(int64(n))
	return n, err
}

// BenchmarkILinkRequest is one waiting pull's round trip on the server:
// envelope parse, verification, claim, the route, and the signed `same`
// answer. "process" runs it in the process (server CPU only); "wire" over
// loopback HTTP/1.1 with a kept connection, and reports the bytes on the
// wire both ways, headers included: the idle cost of one hold.
func BenchmarkILinkRequest(b *testing.B) {
	f := newILinkFake()
	c := newILinkTC()
	f.member(c.key.Public())
	q := opening()
	q.WaitMS = 25000
	body, _ := json.Marshal(q)
	// The parts: the envelope's head read and AUTH parsed, the request's
	// verification, the answer's signature.
	ts0 := &ilinkTS{s: newILinkServer(&Identity{Key: newTestKey()}, f, strings.Repeat("4", 32), time.Now), clock: &tclock{}}
	env0, enc0 := c.seal(b, c.auth(ts0, core.ILinkPull, body, nil), body, nil)
	b.Run("parse", func(b *testing.B) {
		for range b.N {
			hd, err := core.ReadILinkHead(bufio.NewReader(bytes.NewReader(env0)))
			if err != nil {
				b.Fatal(err)
			}
			if _, err := core.ParseILinkRequestAuth(hd.Auth); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("verify", func(b *testing.B) {
		hd, _ := core.ReadILinkHead(bufio.NewReader(bytes.NewReader(env0)))
		pub := c.key.Public()
		for range b.N {
			if !core.VerifyILinkRequest(pub, enc0, hd.Sig) {
				b.Fatal("does not verify")
			}
		}
	})
	b.Run("sign", func(b *testing.B) {
		for range b.N {
			if _, err := core.SignILinkResponse(ts0.s.id.Key, enc0); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("process", func(b *testing.B) {
		setVar(b, &ilinkMemberBurst, 1e9)
		setVar(b, &ilinkVerifyBurst, 1e9)
		id := &Identity{Key: newTestKey()}
		clock := &tclock{}
		s := newILinkServer(id, f, strings.Repeat("2", 32), clock.now)
		ts := &ilinkTS{s: s, id: id, f: f, clock: clock}
		envs := make([][]byte, b.N)
		for i := range envs {
			envs[i], _ = c.seal(b, c.auth(ts, core.ILinkPull, body, nil), body, nil)
		}
		setVar(b, &pullRatePerSec, 1e9)
		s.pulls = newPullServer(s.closing, f)
		bytesOut := 0
		b.ResetTimer()
		for i := range b.N {
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/l/v3/pull", bytes.NewReader(envs[i])))
			if rec.Code != 200 {
				b.Fatalf("%d %q", rec.Code, rec.Body.Bytes())
			}
			bytesOut = rec.Body.Len()
		}
		b.ReportMetric(float64(len(envs[0])), "req-B")
		b.ReportMetric(float64(bytesOut), "resp-B")
	})
	b.Run("wire", func(b *testing.B) {
		setVar(b, &ilinkMemberBurst, 1e9)
		setVar(b, &ilinkVerifyBurst, 1e9)
		setVar(b, &pullRatePerSec, 1e9)
		setVar(b, &pullRateBurst, 1e9)
		id := &Identity{Key: newTestKey()}
		clock := &tclock{}
		s := newILinkServer(id, f, strings.Repeat("3", 32), clock.now)
		ln, _ := net.Listen("tcp", "127.0.0.1:0")
		var n atomic.Int64
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- ServeILink(ctx, byteLn{ln, &n}, s) }()
		defer func() { cancel(); <-done }()
		ts := &ilinkTS{s: s, id: id, f: f, clock: clock, addr: ln.Addr().String(), url: "http://" + ln.Addr().String()}
		envs := make([][]byte, b.N)
		encs := make([][]byte, b.N)
		for i := range envs {
			envs[i], encs[i] = c.seal(b, c.auth(ts, core.ILinkPull, body, nil), body, nil)
		}
		c.hello(b, ts) // open the connection
		n.Store(0)
		b.ResetTimer()
		for i := range b.N {
			if r := c.post(b, ts, core.ILinkPull, envs[i], encs[i], ""); r.status != 200 {
				b.Fatal(r)
			}
		}
		b.StopTimer()
		b.ReportMetric(float64(n.Load())/float64(b.N), "wire-B/op")
	})
}
