package peer

// The inspectable link's requester (PROTOCOL 11, DESIGN "The inspectable
// link"): pulls, joins and file transfers over plain HTTPS that a
// network's TLS inspection or a hosting ingress can read, every request
// and every answer signed by machine keys. TLS here is ordinary, verified
// against the system's roots; it does not authenticate members, the
// signatures do.
//
// The order of one attempt (PROTOCOL 11.7, "Client order"): the status
// line and headers (at most 16 KiB; any content coding refuses it); the
// envelope head (at most 12,500 bytes); cheap binding checks (route, rh,
// node, aud, st, run); the signature; only then BODY and CHUNK, within
// the directional limits and a global budget of buffered bytes, checked
// against h, ch and cl; only then is anything handed to the node. An
// answer that is unsigned or does not verify is never data and never a
// refusal: at most it is a hint for one recovery per logical call.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

// Limits and times of the link client. Variables so tests can shorten
// them.
var (
	// ilinkTimeout bounds one request other than a waiting pull (which
	// adds its wait_ms) and a join or file transfer (their own below).
	ilinkTimeout      = 30 * time.Second
	ilinkHelloTimeout = 15 * time.Second
	// ilinkHelloMaxRTT: a hello answer whose round trip took longer sets
	// no clock offset (PROTOCOL 11.7: the error is then at most 5 s).
	ilinkHelloMaxRTT = 10 * time.Second
	// ilinkHelloEvery: at most one recovery hello per (peer, URL) this often.
	ilinkHelloEvery = 10 * time.Second
	// ilinkBodyBudget is the most bytes of answer bodies buffered at once,
	// for every peer and URL together.
	ilinkBodyBudget int64 = 64 << 20
	// ilinkBufSize is the reader's buffer: the head (12,500 bytes) fits.
	ilinkBufSize = 16 << 10
)

// Hint codes of an unsigned 401 (PROTOCOL 11.7, 11.11).
const (
	hintClockSkew  = "clock_skew"
	hintStaleRun   = "stale_run"
	hintUnknownKey = "unknown_key"
)

// ILinkError is an attempt or a call over the link that ended without a
// usable signed answer: a transport failure, backed off as one (PROTOCOL
// 4.6). Reason is short text for status; it never holds a body.
type ILinkError struct {
	URL    string
	Reason string
}

func (e *ILinkError) Error() string { return "link " + e.URL + ": " + e.Reason }

// IsILinkTransportFailure reports whether err is a link transport failure.
func IsILinkTransportFailure(err error) bool {
	var e *ILinkError
	return errors.As(err, &e)
}

// ILinkClient is the link's requester: node.PullTransport-like calls
// addressed by link URL, used by the Chooser. Safe for concurrent use.
type ILinkClient struct {
	id   *Identity
	self string
	// Proxy, if set, carries the dials it applies to through an HTTP
	// proxy a person named (L5's ProxyDialer, raw tunnel; TLS to the link
	// URL's host runs inside it). Set before use.
	Proxy *ProxyDialer
	// Resolve looks up a link URL's host when no proxy applies; nil: the
	// system's resolver. Set before use.
	Resolve node.Resolver

	now    func() time.Time // wall clock with its monotonic reading
	roots  *x509.CertPool   // nil: the system's roots (tests set theirs)
	anyIP  bool             // tests: an https URL may resolve to loopback
	hc     *http.Client
	budget *byteBudget

	mu    sync.Mutex
	urls  map[[2]string]*ilinkURL // per (peer, URL): run, offset, key
	holds map[string]*holdEstimate
}

// ilinkURL is what the client knows of one (peer, URL) from that URL's
// last live hello. Fields other than mu are guarded by the client's mu.
type ilinkURL struct {
	hello   sync.Mutex // one hello at a time per (peer, URL)
	key     *core.PublicKey
	run     string
	offset  time.Duration
	gen     uint64    // counts hellos installed
	helloAt time.Time // when the last hello was sent (monotonic)
	sendKey bool      // an unknown_key hint was seen: requests carry key
}

// ilinkSnap is the state an attempt was built from.
type ilinkSnap struct {
	key     *core.PublicKey
	run     string
	offset  time.Duration
	gen     uint64
	sendKey bool
}

// NewILinkClient makes a link client for id.
func NewILinkClient(id *Identity) *ILinkClient {
	c := &ILinkClient{id: id, self: id.NodeID(), now: time.Now, budget: newByteBudget(ilinkBodyBudget),
		urls: map[[2]string]*ilinkURL{}, holds: map[string]*holdEstimate{}}
	c.hc = c.newHTTPClient()
	return c
}

func (c *ILinkClient) newHTTPClient() *http.Client {
	protos := new(http.Protocols)
	protos.SetHTTP1(true)
	protos.SetHTTP2(true) // when the TLS ALPN gives it
	dialer := &net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}
	tr := &http.Transport{
		Proxy: nil, // never from the environment: the dial below names the proxy
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return c.dial(ctx, dialer, network, addr)
		},
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: c.roots},
		// Identity coding only: no Accept-Encoding is sent and nothing is
		// decompressed; a coded answer is refused (readAnswer).
		DisableCompression:     true,
		MaxResponseHeaderBytes: core.ILinkAnswerHeaders,
		IdleConnTimeout:        pullIdleTimeout,
		Protocols:              protos,
		// HTTP/2 buffers answer bytes before readAnswer reserves them:
		// small windows keep that bounded (one connection per URL).
		HTTP2: &http.HTTP2Config{MaxReceiveBufferPerConnection: 1 << 20, MaxReceiveBufferPerStream: 512 << 10,
			SendPingTimeout: 30 * time.Second, PingTimeout: 15 * time.Second},
	}
	return &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error {
		return errors.New("redirects are not followed")
	}}
}

// setRoots replaces the roots TLS is verified against (tests).
func (c *ILinkClient) setRoots(p *x509.CertPool) {
	c.roots = p
	c.hc = c.newHTTPClient()
}

// Close closes idle connections.
func (c *ILinkClient) Close() { c.hc.CloseIdleConnections() }

// dial reaches addr, the host:port of a link URL. Through a proxy that
// applies, the proxy resolves the name. Otherwise a name is resolved
// once, here, and refused if every answer is loopback, unspecified or
// link-local (PROTOCOL 11.1); a plain http:// URL, accepted only to a
// loopback address, is dialled as written.
func (c *ILinkClient) dial(ctx context.Context, d *net.Dialer, network, addr string) (net.Conn, error) {
	if c.Proxy.Applies(addr) {
		return c.Proxy.DialContext(ctx, addr)
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if plainLoopback(ctx) {
		return d.DialContext(ctx, network, addr)
	}
	var ips []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = []netip.Addr{ip}
	} else {
		resolve := c.Resolve
		if resolve == nil {
			resolve = node.DefaultResolver
		}
		if ips, err = resolve(ctx, host); err != nil {
			return nil, err
		}
	}
	var last error = errors.New("the name gives no address that may be dialled (loopback, unspecified or link-local)")
	for _, ip := range ips {
		ip = ip.Unmap()
		if !c.anyIP && (ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()) {
			continue
		}
		conn, err := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		last = err
		if ctx.Err() != nil {
			break
		}
	}
	return nil, last
}

type plainKey struct{}

// attemptStartKey carries where a call records when its last attempt
// (not a hello) was sent: the waiting pull's elapsed time.
type attemptStartKey struct{}

// plainLoopback: the request is to an http:// link URL, which the grammar
// accepts only to a loopback address.
func plainLoopback(ctx context.Context) bool { v, _ := ctx.Value(plainKey{}).(bool); return v }

func (c *ILinkClient) state(peer, u string) *ilinkURL {
	c.mu.Lock()
	defer c.mu.Unlock()
	k := [2]string{peer, u}
	s := c.urls[k]
	if s == nil {
		if len(c.urls) >= 4*maxClients {
			for o := range c.urls {
				delete(c.urls, o)
				break
			}
		}
		s = &ilinkURL{}
		c.urls[k] = s
	}
	return s
}

func (c *ILinkClient) snap(s *ilinkURL) ilinkSnap {
	c.mu.Lock()
	defer c.mu.Unlock()
	return ilinkSnap{key: s.key, run: s.run, offset: s.offset, gen: s.gen, sendKey: s.sendKey}
}

// ---- one attempt ----

// ilinkReq is one request to send: a new nonce and time each attempt.
type ilinkReq struct {
	peer, url, route string
	body, chunk      []byte
	snap             ilinkSnap
	withKey          bool
}

// ilinkAnswer is a signed answer whose signature, binding and hashes
// were checked.
type ilinkAnswer struct {
	auth    core.ILinkResponseAuth
	body    []byte
	chunk   []byte
	release func() // gives back the buffered bytes; idempotent
}

func (a *ilinkAnswer) done() {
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
func (c *ILinkClient) attempt(ctx context.Context, q ilinkReq) (ans *ilinkAnswer, hint string, err error) {
	lu, err := core.ParseLinkURL(q.url)
	if err != nil {
		return nil, "", &ILinkError{URL: q.url, Reason: "not a link URL"}
	}
	fail := func(reason string) (*ilinkAnswer, string, error) {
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
func (c *ILinkClient) readAnswer(ctx context.Context, resp *http.Response, q ilinkReq, reqAuth []byte) (*ilinkAnswer, string, error) {
	fail := func(reason string) (*ilinkAnswer, string, error) {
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
	ans := &ilinkAnswer{auth: ra, release: release}
	bad := func(reason string) (*ilinkAnswer, string, error) {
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
	charge func(context.Context) error) (*ilinkAnswer, error) {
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

// ---- pulls ----

// Pull sends req to peer at link URL u (node.PullTransport for one URL).
// A waiting pull's wait_ms is held to this URL's hold estimate. Every
// request after the first is charged with node.PullAttempt. A signed
// refusal is a *node.PullError (a signed 413 halves the offer, PROTOCOL
// 4.5); anything else that fails is a transport failure.
func (c *ILinkClient) Pull(ctx context.Context, peer, u string, req *node.PullRequest) (*node.PullResponse, error) {
	if !core.ValidNode(peer) {
		return nil, errors.New("peer: bad node id")
	}
	q := *req
	var hold time.Duration
	if q.WaitMS > 0 {
		hold = c.hold(u).current(c.now())
		q.WaitMS = min(q.WaitMS, hold.Milliseconds())
	}
	payload, err := json.Marshal(&q)
	if err != nil {
		return nil, err
	}
	if int64(len(payload)) > core.ILinkBodyMax(core.ILinkPull, false) || int64(len(payload)) > maxPullBody {
		return nil, &node.PullError{Status: http.StatusRequestEntityTooLarge, Code: node.CodeTooLarge, Detail: "not sent"}
	}
	cctx, cancel := context.WithTimeout(ctx, time.Duration(q.WaitMS)*time.Millisecond+ilinkTimeout)
	defer cancel()
	var start time.Time // of the last attempt, not of a hello before it
	cctx = context.WithValue(cctx, attemptStartKey{}, &start)
	ans, err := c.call(cctx, peer, u, core.ILinkPull, payload, nil, false, node.PullAttempt)
	if q.WaitMS > 0 && q.WaitMS == hold.Milliseconds() && ctx.Err() == nil && !start.IsZero() {
		// Only a pull that asked for the whole hold says anything of it.
		c.hold(u).observe(c.now(), c.now().Sub(start), err == nil, hold)
	}
	if err != nil {
		return nil, err
	}
	defer ans.done()
	st := ans.auth.Status
	switch {
	case st == http.StatusOK:
		r, err := node.DecodePullResponse(ans.body)
		if err != nil {
			return nil, &ILinkError{URL: u, Reason: "signed answer is not a pull response"}
		}
		return r, nil
	case st == http.StatusUnauthorized, st == http.StatusBadRequest && errorCode(ans.body) == "bad_hash":
		// Step 8's signed replay, step 9's hash: no fault of the peer's
		// data, a transport failure (PROTOCOL 11.11).
		return nil, &ILinkError{URL: u, Reason: fmt.Sprintf("signed %d %s", st, errorCode(ans.body))}
	}
	return nil, node.DecodePullError(st, ans.body, time.Duration(ans.auth.RetryAfter)*time.Second)
}

// errorCode is the "error" of a signed error BODY, or "".
func errorCode(b []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(b, &e) != nil || len(e.Error) > 64 {
		return ""
	}
	return e.Error
}

// ---- files ----

// fileDeadlineLink bounds one file request of at most 1 MiB.
var fileDeadlineLink = 60 * time.Second

// GetFile asks peer at u for at most 1 MiB of q from q.Offset: one link
// request (node.Files asks again from the next offset). The range and
// total come from signed fields only; the chunk was checked against ch
// and cl before the reply is made.
func (c *ILinkClient) GetFile(ctx context.Context, peer, u string, q node.FileGet) (*node.FileReply, error) {
	if !core.ValidNode(peer) {
		return nil, errors.New("peer: bad node id")
	}
	p := core.ILinkFileParams{Op: core.ILinkGet, Room: q.Room, Msg: q.Msg, SHA384: q.SHA384, Offset: q.Offset}
	params, err := p.Encode()
	if err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, fileDeadlineLink)
	defer cancel()
	ans, err := c.call(cctx, peer, u, core.ILinkFile, params, nil, false, nil)
	if err != nil {
		return nil, err
	}
	st := ans.auth.Status
	fa, err := core.ParseILinkFileAnswer(core.ILinkGet, st, ans.body)
	if err == nil {
		err = core.CheckILinkFileAnswer(core.ILinkGet, ans.auth, fa)
	}
	if err != nil {
		ans.done()
		return nil, &ILinkError{URL: u, Reason: "file answer: " + err.Error()}
	}
	rep := &node.FileReply{Status: st}
	switch st {
	case http.StatusOK, http.StatusPartialContent:
		if fa.Offset != q.Offset {
			ans.done()
			return nil, &ILinkError{URL: u, Reason: "file answer at another offset"}
		}
		rep.Total, rep.Offset, rep.Length = fa.Total, fa.Offset, ans.auth.ChunkLen
		rep.Body = &releaseBody{Reader: bytes.NewReader(ans.chunk), release: ans.done}
		return rep, nil
	case http.StatusAccepted:
		rep.State = fa.State
		rep.RetryAfter = time.Duration(ans.auth.RetryAfter) * time.Second
	case http.StatusUnauthorized:
		ans.done()
		return nil, &ILinkError{URL: u, Reason: "signed 401 " + fa.Error}
	case http.StatusBadRequest:
		if fa.Error == "bad_hash" {
			ans.done()
			return nil, &ILinkError{URL: u, Reason: "signed 400 bad_hash"}
		}
	case http.StatusTooManyRequests, http.StatusServiceUnavailable:
		rep.RetryAfter = time.Duration(ans.auth.RetryAfter) * time.Second
	}
	// A 404 is never an old version on the link (PROTOCOL 11.8): Old stays false.
	ans.done()
	return rep, nil
}

// releaseBody gives the buffered bytes back when closed.
type releaseBody struct {
	*bytes.Reader
	release func()
}

func (b *releaseBody) Close() error { b.release(); return nil }

// PutFile uploads q.Length bytes of body at q.Offset to peer at u, in
// link requests of at most 1 MiB. It returns the status and what the
// receiver then holds: the last signed have. A request that gets no
// signed answer ends the call with an error and never guesses have: the
// uploader's next attempt starts at offset 0, which the receiver accepts
// and which restarts its part (PROTOCOL 11.8).
func (c *ILinkClient) PutFile(ctx context.Context, peer, u string, q node.FilePut, body io.Reader) (int, int64, error) {
	if !core.ValidNode(peer) {
		return 0, 0, errors.New("peer: bad node id")
	}
	if q.Length < 1 || q.Offset < 0 || q.Offset+q.Length > q.Total {
		return 0, 0, errors.New("peer: bad upload range")
	}
	off, end := q.Offset, q.Offset+q.Length
	have := int64(0)
	buf := make([]byte, min(int64(core.ILinkChunkMax), q.Length))
	for off < end {
		n := min(int64(core.ILinkChunkMax), end-off)
		chunk := buf[:n]
		if _, err := io.ReadFull(body, chunk); err != nil {
			return 0, 0, err
		}
		p := core.ILinkFileParams{Op: core.ILinkPut, Room: q.Room, Msg: q.Msg, SHA384: q.SHA384, Offset: off, Total: q.Total}
		params, err := p.Encode()
		if err != nil {
			return 0, 0, err
		}
		cctx, cancel := context.WithTimeout(ctx, fileDeadlineLink)
		ans, err := c.call(cctx, peer, u, core.ILinkFile, params, chunk, false, nil)
		cancel()
		if err != nil {
			return 0, 0, err // no signed answer: no have is guessed
		}
		st := ans.auth.Status
		fa, err := core.ParseILinkFileAnswer(core.ILinkPut, st, ans.body)
		if err == nil {
			err = core.CheckILinkFileAnswer(core.ILinkPut, ans.auth, fa)
		}
		ans.done()
		switch {
		case err != nil:
			return 0, 0, &ILinkError{URL: u, Reason: "file answer: " + err.Error()}
		case st == http.StatusUnauthorized || st == http.StatusBadRequest && fa.Error == "bad_hash":
			return 0, 0, &ILinkError{URL: u, Reason: fmt.Sprintf("signed %d %s", st, fa.Error)}
		case st != http.StatusOK:
			// A refusal stops the upload, after stored chunks too.
			return st, 0, nil
		case fa.Have != off+n || fa.Have > q.Total:
			return 0, 0, &ILinkError{URL: u, Reason: "file answer: have is not offset + cl"}
		}
		have, off = fa.Have, fa.Have
	}
	return http.StatusOK, have, nil
}

// ---- joins ----

// Join sends one join request to the admin machine server at link URL u
// (PROTOCOL 11.9): a hello first, whose key must hash to server; then
// check(server) before any byte of body is sent; then the request,
// signed and carrying this machine's key, which is the joiner's identity
// at the server.
func (c *ILinkClient) Join(ctx context.Context, u, server string, check func(string) error, body []byte) (node.JoinReply, error) {
	if !core.ValidNode(server) {
		return node.JoinReply{}, errors.New("peer: a link join needs the admin machine's node id")
	}
	cctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	s := c.state(server, u)
	if err := c.hello(cctx, server, u, s, c.snap(s).gen, false); err != nil {
		return node.JoinReply{}, err
	}
	if err := check(server); err != nil {
		return node.JoinReply{}, err
	}
	ans, err := c.call(cctx, server, u, core.ILinkJoin, body, nil, true, nil)
	if err != nil {
		return node.JoinReply{}, err
	}
	defer ans.done()
	if ans.auth.Status == http.StatusUnauthorized {
		return node.JoinReply{}, &ILinkError{URL: u, Reason: "signed 401 " + errorCode(ans.body)}
	}
	return node.JoinReply{Status: ans.auth.Status, Body: bytes.Clone(ans.body),
		RetryAfter: time.Duration(ans.auth.RetryAfter) * time.Second}, nil
}

// ---- buffered bytes ----

// byteBudget bounds the answer bytes buffered at once.
type byteBudget struct {
	mu   sync.Mutex
	free int64
	max  int64
	wake chan struct{}
}

func newByteBudget(n int64) *byteBudget {
	return &byteBudget{free: n, max: n, wake: make(chan struct{})}
}

// take reserves n bytes, waiting while they are not free; release gives
// them back (once).
func (b *byteBudget) take(ctx context.Context, n int64) (release func(), err error) {
	n = min(max(n, 0), b.max)
	for {
		b.mu.Lock()
		if b.free >= n {
			b.free -= n
			b.mu.Unlock()
			var once sync.Once
			return func() {
				once.Do(func() {
					b.mu.Lock()
					b.free += n
					close(b.wake)
					b.wake = make(chan struct{})
					b.mu.Unlock()
				})
			}, nil
		}
		w := b.wake
		b.mu.Unlock()
		select {
		case <-w:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// ---- the waiting pull's hold (PROTOCOL 11.10, DESIGN D) ----

// The hold estimate of one link URL: a transport estimate, in memory,
// never sent or stored.
var (
	holdStart  = 25 * time.Second
	holdFloor  = 10 * time.Second
	holdMax    = 55 * time.Second
	holdStep   = 5 * time.Second
	holdNear   = 2 * time.Second // two cuts within this of each other, this short of the hold
	holdFulls  = 10              // full holds before a step up
	holdExpiry = time.Hour       // after the last cut that lowered it
)

type holdEstimate struct {
	mu        sync.Mutex
	hold      time.Duration
	lastCut   time.Duration // elapsed of the previous cut; 0: none in a row
	loweredAt time.Time
	fulls     int
}

func (c *ILinkClient) hold(u string) *holdEstimate {
	c.mu.Lock()
	defer c.mu.Unlock()
	h := c.holds[u]
	if h == nil {
		if len(c.holds) >= maxClients {
			for o := range c.holds {
				delete(c.holds, o)
				break
			}
		}
		h = &holdEstimate{hold: holdStart}
		c.holds[u] = h
	}
	return h
}

// current is the hold to ask for now.
func (h *holdEstimate) current(now time.Time) time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.expire(now)
	return h.hold
}

func (h *holdEstimate) expire(now time.Time) {
	if !h.loweredAt.IsZero() && now.Sub(h.loweredAt) >= holdExpiry {
		h.hold, h.loweredAt, h.lastCut, h.fulls = holdStart, time.Time{}, 0, 0
	}
}

// observe records how a waiting pull that asked for asked ended: signed,
// with a signed answer, after elapsed. Two cuts in a row (no signed
// answer) within holdNear of each other and at least holdNear short of
// the hold lower it to 80 % of that time, not below holdFloor; holdFulls
// answers that waited the whole hold raise it by holdStep, up to holdMax.
func (h *holdEstimate) observe(now time.Time, elapsed time.Duration, signed bool, asked time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.expire(now)
	if signed {
		h.lastCut = 0
		if asked > 0 && elapsed >= asked-holdNear {
			if h.fulls++; h.fulls >= holdFulls {
				h.fulls = 0
				h.hold = min(holdMax, h.hold+holdStep)
			}
		}
		return
	}
	h.fulls = 0
	if elapsed > h.hold-holdNear {
		h.lastCut = 0 // not short of the hold: a timeout, not a cut
		return
	}
	prev := h.lastCut
	h.lastCut = elapsed
	if prev == 0 || (elapsed-prev).Abs() > holdNear {
		return
	}
	h.hold = max(holdFloor, min(elapsed, prev)*8/10)
	h.loweredAt = now
	h.lastCut = 0
}

// HoldFor is the current hold estimate of link URL u (status, tests).
func (c *ILinkClient) HoldFor(u string) time.Duration { return c.hold(u).current(c.now()) }
