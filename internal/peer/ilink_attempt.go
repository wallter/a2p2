package peer

// One attempt and one logical call over the link: the request and
// reply envelopes, the nonce, attempt and readAnswer, and call's one recovery.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// ---- one attempt ----

// ilinkReq is one request to send: a new nonce and time each attempt.
type ilinkReq struct {
	peer, url, route string
	body, chunk      []byte
	snap             ilinkSnap
	withKey          bool
}

// ilinkReply is a signed answer whose signature, binding and hashes
// were checked.
type ilinkReply struct {
	auth    core.ILinkResponseAuth
	body    []byte
	chunk   []byte
	release func() // gives back the buffered bytes; idempotent
}

func (a *ilinkReply) done() {
	if a != nil && a.release != nil {
		a.release()
	}
}

func newNonce() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// attempt sends one request and reads its one answer. hint is set only
// for an unsigned 401 naming a recovery code; err is then a transport
// failure too.
func (c *ILinkClient) attempt(ctx context.Context, q ilinkReq) (ans *ilinkReply, hint string, err error) {
	lu, err := core.ParseLinkURL(q.url)
	if err != nil {
		return nil, "", &ILinkError{URL: q.url, Reason: "not a link URL"}
	}
	fail := func(reason string) (*ilinkReply, string, error) {
		return nil, "", &ILinkError{URL: q.url, Reason: reason}
	}
	nonce, err := newNonce()
	if err != nil {
		return nil, "", err
	}
	hello := q.route == core.ILinkHello
	a := core.ILinkRequestAuth{Route: q.route, Aud: q.peer, Nonce: nonce}
	var sig []byte
	var authB []byte
	if hello {
		// The unadjusted clock: the offset is what this hello measures.
		a.Time = core.ILinkTime(c.now())
		if authB, err = a.Encode(); err != nil {
			return nil, "", err
		}
	} else {
		a.Time = core.ILinkTime(c.now().Add(q.snap.offset))
		a.Node, a.Run, a.BodyHash = c.self, q.snap.run, core.ILinkHash(q.body)
		if len(q.chunk) > 0 {
			a.ChunkHash, a.ChunkLen = core.ILinkHash(q.chunk), int64(len(q.chunk))
		}
		if q.withKey {
			a.Key = core.ILinkKey(c.id.Key.Public())
		}
		if authB, err = a.Encode(); err != nil {
			return nil, "", err
		}
		if sig, err = core.SignILinkRequest(c.id.Key, authB); err != nil {
			return nil, "", err
		}
	}
	var buf bytes.Buffer
	if err := core.WriteILinkEnvelope(&buf, authB, sig, q.body, q.chunk); err != nil {
		return nil, "", err
	}
	ctx = context.WithValue(ctx, plainKey{}, lu.Scheme == "http")
	if p, ok := ctx.Value(attemptStartKey{}).(*time.Time); ok && !hello {
		*p = c.now()
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, lu.Route(q.route), bytes.NewReader(buf.Bytes()))
	if err != nil {
		return fail("request: " + err.Error())
	}
	// The transport may not send these bytes again (an HTTP/2 retry after
	// REFUSED_STREAM or GOAWAY): every attempt is signed anew with its own
	// nonce and charged here.
	hr.GetBody = nil
	if len(q.chunk) > 0 {
		hr.Header.Set("Content-Type", "application/octet-stream")
	} else {
		hr.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(hr)
	if err != nil {
		if resp != nil {
			resp.Body.Close()
		}
		return fail(transportText(err))
	}
	defer resp.Body.Close()
	return c.readAnswer(ctx, resp, q, authB)
}

// transportText is a short reason for a failed request, without the
// "Post <url>:" prefix that net/http adds.
func transportText(err error) string {
	var ue interface{ Unwrap() error }
	if errors.As(err, &ue) && strings.HasPrefix(err.Error(), "Post ") {
		if in := ue.Unwrap(); in != nil {
			return in.Error()
		}
	}
	return err.Error()
}

// readAnswer applies the client order to one answer.
func (c *ILinkClient) readAnswer(ctx context.Context, resp *http.Response, q ilinkReq, reqAuth []byte) (*ilinkReply, string, error) {
	fail := func(reason string) (*ilinkReply, string, error) {
		return nil, "", &ILinkError{URL: q.url, Reason: reason}
	}
	// 1. Headers: identity coding only (DisableCompression leaves any
	// coding in place, so it is seen here and refused).
	if ce := resp.Header.Get("Content-Encoding"); ce != "" && !strings.EqualFold(ce, "identity") || resp.Uncompressed {
		return fail("a coded answer (" + clip(ce, 32) + ")")
	}
	entity := core.ILinkEntityMax(q.route, true)
	if resp.ContentLength > entity {
		return fail(fmt.Sprintf("unsigned %d, longer than any answer", resp.StatusCode))
	}
	br := bufio.NewReaderSize(io.LimitReader(resp.Body, entity+1), ilinkBufSize)
	// 2. The head; anything else is unsigned: at most 256 bytes are read,
	// for a hint.
	if p, err := br.Peek(len(`{"auth":`)); err != nil || string(p) != `{"auth":` {
		hint := readHint(resp.StatusCode, br)
		return nil, hint, &ILinkError{URL: q.url, Reason: unsignedText(resp.StatusCode, hint)}
	}
	head, err := core.ReadILinkHead(br)
	if err != nil {
		return fail(fmt.Sprintf("unsigned %d (head: %v)", resp.StatusCode, err))
	}
	ra, err := core.ParseILinkResponseAuth(head.Auth)
	if err != nil || head.Sig == nil {
		return fail(fmt.Sprintf("unsigned %d (auth)", resp.StatusCode))
	}
	// 3. Cheap binding checks, before any signature work.
	hello := q.route == core.ILinkHello
	key := q.snap.key
	switch {
	case ra.Route != q.route:
		return fail("answer for another route")
	case !ra.Answers(reqAuth):
		return fail("answer to another request")
	case ra.Status != resp.StatusCode:
		return fail("signed status differs from the HTTP status")
	case ra.Node != q.peer:
		return fail("answer from another node")
	case !hello && ra.Aud != c.self:
		return fail("answer for another machine")
	case !hello && ra.Run != q.snap.run:
		return fail("answer from another run")
	}
	if hello {
		k, err := core.ParseILinkKey(ra.Key)
		if err != nil || k.NodeID() != q.peer {
			return fail("hello key is not the peer's")
		}
		key = k
	}
	if key == nil {
		return fail("no key for the peer")
	}
	// 4. The signature.
	if !core.VerifyILinkResponse(key, head.Auth, head.Sig) {
		return fail("signature does not verify")
	}
	// 5. Only now the body, within the limits and the buffered budget.
	want := entity
	if resp.ContentLength >= 0 {
		want = resp.ContentLength
	}
	release, err := c.budget.take(ctx, want)
	if err != nil {
		return fail("waiting for buffer space: " + err.Error())
	}
	ans := &ilinkReply{auth: ra, release: release}
	bad := func(reason string) (*ilinkReply, string, error) {
		ans.done()
		return fail(reason)
	}
	if q.route == core.ILinkFile {
		params, sum, err := core.ReadILinkFileParams(br)
		if err != nil {
			return bad("body: " + err.Error())
		}
		chunk, csum, err := core.ReadILinkChunk(br, ra.ChunkLen)
		switch {
		case err != nil:
			return bad("chunk: " + err.Error())
		case sum != ra.BodyHash:
			return bad("body does not match its signed hash")
		case int64(len(chunk)) != ra.ChunkLen || len(chunk) > 0 && csum != ra.ChunkHash:
			return bad("chunk does not match its signed hash and length")
		}
		ans.body, ans.chunk = params, chunk
	} else {
		body, sum, err := core.ReadILinkJSONBody(br, core.ILinkBodyMax(q.route, true))
		switch {
		case err != nil:
			return bad("body: " + err.Error())
		case sum != ra.BodyHash:
			return bad("body does not match its signed hash")
		}
		ans.body = body
	}
	return ans, "", nil
}

// readHint reads at most ILinkHintMax bytes of an unsigned answer for the
// error code of an unsigned 401; any other status gives no hint.
func readHint(status int, r io.Reader) string {
	b, _ := io.ReadAll(io.LimitReader(r, core.ILinkHintMax))
	if status != http.StatusUnauthorized {
		return ""
	}
	rest, ok := bytes.CutPrefix(bytes.TrimLeft(b, " \t\r\n"), []byte(`{"error":"`))
	if !ok {
		return ""
	}
	code, _, ok := bytes.Cut(rest, []byte(`"`))
	if !ok {
		return ""
	}
	switch s := string(code); s {
	case hintClockSkew, hintStaleRun, hintUnknownKey:
		return s
	}
	return ""
}

func unsignedText(status int, hint string) string {
	if hint != "" {
		return fmt.Sprintf("unsigned %d %s", status, hint)
	}
	return fmt.Sprintf("unsigned %d", status)
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// ---- one logical call: attempts and one recovery ----

// call sends one logical request (one pull, one file request, one join
// request) to peer at u: a hello first when this (peer, URL) has none,
// then the request; on an unsigned hint, at most one recovery (a hello
// then one new attempt, or one new attempt carrying key). Every request
// after the first of the call is charged to charge (nil: none), so that
// each attempt that may reach the wire is paid for (PROTOCOL 11.7). A
// second hint, a spent recovery or a refused charge end the call as a
// transport failure. The caller must call done on the answer.
func (c *ILinkClient) call(ctx context.Context, peer, u, route string, body, chunk []byte, withKey bool,
	charge func(context.Context) error) (*ilinkReply, error) {
	s := c.state(peer, u)
	sent := 0
	pay := func() error {
		sent++
		if sent > 1 && charge != nil {
			return charge(ctx)
		}
		return nil
	}
	if sn := c.snap(s); sn.key == nil || sn.run == "" {
		if err := pay(); err != nil {
			return nil, err
		}
		if err := c.hello(ctx, peer, u, s, sn.gen, false); err != nil {
			return nil, err
		}
	}
	recovered := false
	for {
		if err := pay(); err != nil {
			return nil, err
		}
		sn := c.snap(s)
		ans, hint, err := c.attempt(ctx, ilinkReq{peer: peer, url: u, route: route, body: body, chunk: chunk,
			snap: sn, withKey: withKey || sn.sendKey})
		if err == nil {
			return ans, nil
		}
		if hint == "" || recovered || ctx.Err() != nil {
			return nil, err
		}
		recovered = true
		switch hint {
		case hintUnknownKey:
			c.mu.Lock()
			s.sendKey = true
			c.mu.Unlock()
		case hintClockSkew, hintStaleRun:
			if err := pay(); err != nil {
				return nil, err
			}
			if herr := c.hello(ctx, peer, u, s, sn.gen, true); herr != nil {
				return nil, errors.Join(err, herr)
			}
		}
	}
}

// errHelloTooSoon: a recovery hello to this URL was sent less than
// ilinkHelloEvery ago and gave nothing newer than the failed attempt.
var errHelloTooSoon = errors.New("a hello to this URL was sent less than 10 s ago")

// hello sends a hello to peer at u and installs its answer's key, run and
// (if the round trip was short) clock offset for this (peer, URL). seen
// is the generation the caller's failed attempt was built from: if a
// hello since then installed a newer one, nothing is sent. recovery: the
// hello answers a hint, at most one per ilinkHelloEvery.
func (c *ILinkClient) hello(ctx context.Context, peer, u string, s *ilinkURL, seen uint64, recovery bool) error {
	s.hello.Lock()
	defer s.hello.Unlock()
	c.mu.Lock()
	gen, at, known := s.gen, s.helloAt, s.key != nil
	c.mu.Unlock()
	if gen != seen && known {
		return nil // another call's hello is newer than what failed
	}
	start := c.now()
	if recovery && !at.IsZero() && start.Sub(at) < ilinkHelloEvery {
		return &ILinkError{URL: u, Reason: errHelloTooSoon.Error()}
	}
	c.mu.Lock()
	s.helloAt = start
	c.mu.Unlock()
	hctx, cancel := context.WithTimeout(ctx, ilinkHelloTimeout)
	defer cancel()
	ans, _, err := c.attempt(hctx, ilinkReq{peer: peer, url: u, route: core.ILinkHello, body: []byte(core.ILinkHelloRequestBody)})
	if err != nil {
		return err
	}
	defer ans.done()
	rtt := c.now().Sub(start)
	if _, err := core.ParseILinkHelloAnswer(ans.body); err != nil {
		return &ILinkError{URL: u, Reason: "hello answer: " + err.Error()}
	}
	server, ok := core.ParseILinkTime(ans.auth.Time)
	if !ok {
		return &ILinkError{URL: u, Reason: "hello answer: bad t"}
	}
	key, _ := core.ParseILinkKey(ans.auth.Key) // checked in readAnswer
	c.mu.Lock()
	defer c.mu.Unlock()
	s.key, s.run = key, ans.auth.Run
	if rtt >= 0 && rtt <= ilinkHelloMaxRTT {
		// The server's time against the midpoint of the round trip.
		s.offset = server.Sub(start.Add(rtt / 2))
	}
	s.gen++
	return nil
}

// Hello sends a hello to peer at u now (net check, a probe of the link)
// and returns the round trip; on success the (peer, URL) state is that
// answer's.
func (c *ILinkClient) Hello(ctx context.Context, peer, u string) (time.Duration, error) {
	s := c.state(peer, u)
	start := time.Now()
	err := c.hello(ctx, peer, u, s, c.snap(s).gen, false)
	return time.Since(start), err
}
