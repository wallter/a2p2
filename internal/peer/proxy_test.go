package peer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

// testProxy is an in-process HTTP CONNECT proxy that records what it saw.
type testProxy struct {
	addr string
	// Set before the first connection.
	status    func(target, auth string) int // nil: 200
	delay     time.Duration                 // before answering
	bigHeader int                           // bytes of extra header in the answer

	mu       sync.Mutex
	requests []string // the raw request head of each CONNECT
	targets  []string
	up, down bytes.Buffer // tunnel bytes, client to server and back
}

func startProxy(t *testing.T, p *testProxy) *testProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p.addr = ln.Addr().String()
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go p.handle(c)
		}
	}()
	return p
}

func (p *testProxy) handle(c net.Conn) {
	defer c.Close()
	var head []byte
	one := make([]byte, 1)
	for !bytes.HasSuffix(head, []byte("\r\n\r\n")) {
		if _, err := c.Read(one); err != nil {
			return
		}
		head = append(head, one[0])
	}
	req := string(head)
	var target, auth string
	for i, ln := range strings.Split(req, "\r\n") {
		if i == 0 {
			if f := strings.Fields(ln); len(f) == 3 && f[0] == "CONNECT" {
				target = f[1]
			}
		} else if v, ok := strings.CutPrefix(ln, "Proxy-Authorization: "); ok {
			auth = v
		}
	}
	p.mu.Lock()
	p.requests = append(p.requests, req)
	p.targets = append(p.targets, target)
	p.mu.Unlock()
	status := 200
	if p.status != nil {
		status = p.status(target, auth)
	}
	time.Sleep(p.delay)
	answer := "HTTP/1.1 " + string(rune('0'+status/100)) + string(rune('0'+status/10%10)) + string(rune('0'+status%10)) + " X\r\n"
	if p.bigHeader > 0 {
		answer += "X-Pad: " + strings.Repeat("a", p.bigHeader) + "\r\n"
	}
	answer += "\r\n"
	if _, err := c.Write([]byte(answer)); err != nil || status/100 != 2 {
		return
	}
	s, err := net.Dial("tcp", target)
	if err != nil {
		return
	}
	defer s.Close()
	var wg sync.WaitGroup
	wg.Add(2)
	pipe := func(dst, src net.Conn, rec *bytes.Buffer) {
		defer wg.Done()
		buf := make([]byte, 4096)
		for {
			n, err := src.Read(buf)
			if n > 0 {
				p.mu.Lock()
				rec.Write(buf[:n])
				p.mu.Unlock()
				dst.Write(buf[:n])
			}
			if err != nil {
				dst.Close()
				return
			}
		}
	}
	go pipe(s, c, &p.up)
	go pipe(c, s, &p.down)
	wg.Wait()
}

func (p *testProxy) seen() (targets []string, up, down []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.targets...), append([]byte(nil), p.up.Bytes()...), append([]byte(nil), p.down.Bytes()...)
}

// request is the raw head of the i-th CONNECT, read under the lock.
func (p *testProxy) request(i int) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if i >= len(p.requests) {
		return ""
	}
	return p.requests[i]
}

func mustProxy(t *testing.T, p *testProxy, user, noProxy string) *ProxyDialer {
	t.Helper()
	u := "http://" + p.addr
	if user != "" {
		u = "http://" + user + "@" + p.addr
	}
	d, err := NewProxyDialer(u, noProxy)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// A pull through a CONNECT proxy completes the pinned handshake and the
// session proof end to end; the proxy saw the CONNECT line and ciphertext.
//
// Requirements: T3, T7
func TestProxyPullThroughConnectKeepsPinnedTLSAndTheProxySeesOnlyCiphertext(t *testing.T) {
	a, b := newPM(t, "alice", true), newPM(t, "bob", true)
	room := group(t, a, b)
	b.knows(a)
	px := startProxy(t, &testProxy{})
	b.cl.Proxy = mustProxy(t, px, "", "")
	b.cl.Close() // the join's warm connection to a is not through the proxy
	id := a.send(room, "the secret plan", false)
	b.mustPull(room, a, node.PullOpts{})
	if !b.holds(room, id) {
		t.Fatal("the message did not arrive through the proxy")
	}
	targets, up, down := px.seen()
	if len(targets) == 0 || targets[0] != a.addr {
		t.Fatalf("proxy saw CONNECT to %v, want %s", targets, a.addr)
	}
	if !strings.HasPrefix(px.request(0), "CONNECT "+a.addr+" HTTP/1.1\r\nHost: "+a.addr+"\r\n") {
		t.Fatalf("CONNECT line: %q", px.request(0))
	}
	if len(up) < 200 || len(down) < 200 || up[0] != 0x16 || down[0] != 0x16 {
		t.Fatalf("tunnel did not carry TLS handshakes: %d up, %d down bytes", len(up), len(down))
	}
	for _, plain := range []string{"the secret plan", "HTTP/", "POST ", "team"} {
		if bytes.Contains(up, []byte(plain)) || bytes.Contains(down, []byte(plain)) {
			t.Fatalf("the proxy saw %q in the tunnel", plain)
		}
	}
}

// A join through the proxy: the invite's address is dialled with CONNECT
// and the admin's session proof is checked inside the tunnel.
//
// Requirements: T3, T7, P3
func TestProxyJoinThroughConnectKeepsPinnedTLSAndTheProxySeesOnlyCiphertext(t *testing.T) {
	ida, idb := newID(t), newID(t)
	a, b := machine(t, ida), machine(t, idb)
	h := &joinH{js: node.NewJoinServer(a)}
	addr := serve(t, ida, h, nil)
	room, err := a.CreateRoom(bg, "team")
	if err != nil {
		t.Fatal(err)
	}
	inv, err := a.Invite(bg, room, "", true, []string{addr})
	if err != nil {
		t.Fatal(err)
	}
	px := startProxy(t, &testProxy{})
	jc := NewJoinClient(idb)
	jc.Proxy = mustProxy(t, px, "", "")
	j := node.NewJoiner(b, jc, node.JoinerOpts{Name: "bee", Sleep: noSleep})
	p, err := j.JoinPreview(bg, inv.Token, false)
	if err != nil || p.Admin != ida.NodeID() {
		t.Fatalf("preview: %+v %v", p, err)
	}
	targets, up, down := px.seen()
	if len(targets) != 1 || targets[0] != addr || h.bodies.Load() != 1 {
		t.Fatalf("proxy saw %v; server bodies %d", targets, h.bodies.Load())
	}
	if len(up) < 200 || up[0] != 0x16 || bytes.Contains(up, []byte("POST")) || bytes.Contains(down, []byte("team")) {
		t.Fatalf("tunnel not ciphertext: %d up bytes", len(up))
	}
}

// A probe through the proxy reaches the key at the address.
//
// Requirements: T3
func TestProxyProbeThroughConnectReachesTheKey(t *testing.T) {
	ida := newID(t)
	addr := serve(t, ida, &countH{}, nil)
	px := startProxy(t, &testProxy{})
	pr := NewProber(newID(t))
	pr.Proxy = mustProxy(t, px, "", "")
	if r := pr.Probe(bg, ida.NodeID(), addr); r.Result != node.ProbeReached {
		t.Fatalf("probe: %+v", r)
	}
	if targets, _, _ := px.seen(); len(targets) != 1 || targets[0] != addr {
		t.Fatalf("proxy saw %v", targets)
	}
}

// Credentials in the proxy URL go out as Basic; a 407 says so without
// repeating them, and a URL that does not parse does not echo them either.
//
// Requirements: T7
func TestProxyBasicCredentialsAreSentAnd407ErrorNeverContainsThem(t *testing.T) {
	srv := serve(t, newID(t), &countH{}, nil)
	px := startProxy(t, &testProxy{status: func(_, auth string) int {
		if auth == "Basic YWxpY2U6czNjcmV0" { // alice:s3cret
			return 200
		}
		return 407
	}})
	c, err := mustProxy(t, px, "alice:s3cret", "").DialContext(bg, srv)
	if err != nil {
		t.Fatalf("right credentials: %v", err)
	}
	c.Close()
	if !strings.Contains(px.request(0), "Proxy-Authorization: Basic YWxpY2U6czNjcmV0\r\n") {
		t.Fatalf("request: %q", px.request(0))
	}
	for _, user := range []string{"alice:wr0ngpass", ""} {
		_, err = mustProxy(t, px, user, "").DialContext(bg, srv)
		var pe *ProxyError
		if !errors.As(err, &pe) || pe.Status != 407 || pe.Code != "proxy_auth" {
			t.Fatalf("user %q: %v", user, err)
		}
		if strings.Contains(err.Error(), "wr0ngpass") || strings.Contains(err.Error(), "s3cret") || strings.Contains(err.Error(), "YWxpY2U") {
			t.Fatalf("error holds credentials: %v", err)
		}
	}
	_, err = NewProxyDialer("http://alice:s3cret@host:notaport", "")
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("bad URL error: %v", err)
	}
	_, err = NewProxyDialer("https://alice:s3cret@host:3128", "")
	if err == nil || strings.Contains(err.Error(), "s3cret") || !strings.Contains(err.Error(), "https://") {
		t.Fatalf("https proxy: %v", err)
	}
	if _, err := NewProxyDialer("http://a:b%0d%0ax@host", ""); err == nil {
		t.Fatal("control characters in credentials accepted")
	}
	if d, _ := NewProxyDialer("http://alice:s3cret@host:8080", ""); strings.Contains(d.String(), "s3cret") || d.String() != "http://host:8080" {
		t.Fatalf("String: %s", d.String())
	}
}

// Hosts, domain suffixes, IP literals and CIDRs of the NO_PROXY list are
// not sent through the proxy, with the httpproxy package's rules.
//
// Requirements: T7
func TestProxyNoProxyHostsSuffixesAndCIDRsAreDialledDirectly(t *testing.T) {
	d, err := NewProxyDialer("http://proxy.example:3128", " Example.com, .corp.test ,10.0.0.0/8,192.168.1.5,[fd00::1]:7443,lan.test:9000,*.star.test, ")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		addr   string
		direct bool
	}{
		{"example.com:7443", true},
		{"EXAMPLE.com:1", true},
		{"a.example.com:7443", true},
		{"badexample.com:7443", false},
		{"x.corp.test:7443", true},
		{"corp.test:7443", false}, // a leading dot is subdomains only
		{"10.2.3.4:7443", true},
		{"11.2.3.4:7443", false},
		{"192.168.1.5:7443", true},
		{"192.168.1.6:7443", false},
		{"[fd00::1]:7443", true},
		{"[fd00::1]:7444", false}, // entry names a port
		{"lan.test:9000", true},
		{"lan.test:9001", false},
		{"q.star.test:1", true},
		{"star.test:1", false}, // *.x is subdomains only, as in httpproxy
		{"other.org:7443", false},
	} {
		if got := !d.Applies(tc.addr); got != tc.direct {
			t.Errorf("%s: direct %v, want %v", tc.addr, got, tc.direct)
		}
	}
	if all, _ := NewProxyDialer("http://p:1", "*"); all.Applies("8.8.8.8:1") {
		t.Error("* did not exempt everything")
	}
	var none *ProxyDialer
	if none.Applies("8.8.8.8:1") {
		t.Error("a nil dialer applies")
	}
	// Live: the member's address is in NO_PROXY, so the proxy sees nothing.
	a, b := newPM(t, "alice", true), newPM(t, "bob", true)
	room := group(t, a, b)
	b.knows(a)
	px := startProxy(t, &testProxy{})
	b.cl.Proxy = mustProxy(t, px, "", "127.0.0.0/8")
	b.cl.Close()
	a.send(room, "direct", false)
	b.mustPull(room, a, node.PullOpts{})
	if targets, _, _ := px.seen(); len(targets) != 0 {
		t.Fatalf("proxy saw %v for an address in NO_PROXY", targets)
	}
}

// A proxy that never answers is cut at the context's deadline, and one
// whose answer outgrows the limit is cut at the limit.
//
// Requirements: T7
func TestProxySlowAnswerIsCutByTheDeadlineAndOversizedHeadersByTheLimit(t *testing.T) {
	slow := startProxy(t, &testProxy{delay: 30 * time.Second})
	ctx, cancel := context.WithTimeout(bg, 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := mustProxy(t, slow, "", "").DialContext(ctx, "127.0.0.1:1")
	if err == nil || !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 5*time.Second {
		t.Fatalf("slow proxy: %v after %v", err, time.Since(start))
	}
	big := startProxy(t, &testProxy{bigHeader: 2 * proxyMaxHeader})
	_, err = mustProxy(t, big, "", "").DialContext(bg, "127.0.0.1:1")
	if err == nil || !strings.Contains(err.Error(), "longer than") {
		t.Fatalf("oversized headers: %v", err)
	}
	// A proxy that answers something that is not HTTP.
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err == nil {
			io.WriteString(c, "SSH-2.0-nope\r\n\r\n")
			c.Close()
		}
	}()
	d, _ := NewProxyDialer("http://"+ln.Addr().String(), "")
	if _, err := d.DialContext(bg, "127.0.0.1:1"); err == nil || !strings.Contains(err.Error(), "not an HTTP status line") {
		t.Fatalf("garbage answer: %v", err)
	}
}

// A proxy that refuses the first address leaves the pull to the next
// address of the peer, which it allows.
//
// Requirements: T7, D4
func TestProxyRefusalFailsThatAddressAndThePullTriesTheNext(t *testing.T) {
	a, b := newPM(t, "alice", true), newPM(t, "bob", true)
	room := group(t, a, b)
	bad := "127.0.0.1:9" // the proxy refuses this one
	b.book.Learn(a.node(), []string{bad, a.addr}, time.Now())
	b.book.Failed(a.node(), a.addr, time.Now()) // so that bad is tried first
	px := startProxy(t, &testProxy{status: func(target, _ string) int {
		if target == bad {
			return 403
		}
		return 200
	}})
	b.cl.Proxy = mustProxy(t, px, "", "")
	b.cl.Close()
	id := a.send(room, "second address", false)
	b.mustPull(room, a, node.PullOpts{})
	if !b.holds(room, id) {
		t.Fatal("the pull did not reach the second address")
	}
	targets, _, _ := px.seen()
	if len(targets) < 2 || !strings.Contains(strings.Join(targets, " "), bad) {
		t.Fatalf("proxy saw %v", targets)
	}
	var pe *ProxyError
	_, err := mustProxy(t, px, "", "").DialContext(bg, bad)
	if !errors.As(err, &pe) || pe.Status != 403 || pe.Code != "proxy_refused" {
		t.Fatalf("403: %v", err)
	}
}

// A name another machine gave is never dialled through a proxy, since the
// proxy would resolve it out of reach of the address rule.
//
// Requirements: T7
func TestProxyNameFromAnotherMachineIsNotDialledThroughTheProxy(t *testing.T) {
	b := newPM(t, "bob", false)
	px := startProxy(t, &testProxy{})
	b.cl.Proxy = mustProxy(t, px, "", "")
	var lookups atomic.Int64
	b.cl.Resolve = func(context.Context, string) ([]netip.Addr, error) {
		lookups.Add(1)
		return []netip.Addr{netip.MustParseAddr("192.0.2.10")}, nil
	}
	peerKey := newID(t).NodeID()
	b.book.Heard(peerKey, []string{"member.example.com:7443"}, time.Now())
	_, err := b.cl.Pull(bg, peerKey, &node.PullRequest{})
	if err == nil {
		t.Fatal("pulled from a name")
	}
	if targets, _, _ := px.seen(); len(targets) != 0 || lookups.Load() != 0 {
		t.Fatalf("proxy saw %v; %d lookups", targets, lookups.Load())
	}
}

// A name that NO_PROXY exempts is looked up here and dialled directly at
// the addresses it gives, never sent through the proxy as an IP.
//
// Requirements: T7
func TestProxyNoProxyHostnameStaysDirectAfterItIsResolved(t *testing.T) {
	b := newPM(t, "bob", false)
	var lookups atomic.Int64
	b.cl.Resolve = func(context.Context, string) ([]netip.Addr, error) {
		lookups.Add(1)
		return []netip.Addr{netip.MustParseAddr("198.51.100.7")}, nil
	}
	peerKey := newID(t).NodeID()
	b.book.Heard(peerKey, []string{"member.example.com:7443"}, time.Now())
	px := startProxy(t, &testProxy{})
	b.cl.Proxy = mustProxy(t, px, "", "member.example.com")
	ctx, cancel := context.WithTimeout(bg, 5*time.Second)
	defer cancel()
	// The direct dial to the documentation address fails or times out.
	_, err := b.cl.Pull(ctx, peerKey, &node.PullRequest{})
	if err == nil {
		t.Fatal("pulled from nowhere")
	}
	if targets, _, _ := px.seen(); len(targets) != 0 || lookups.Load() != 1 {
		t.Fatalf("proxy saw %v; %d lookups", targets, lookups.Load())
	}
}

// A name another machine gave is skipped before the attempt is counted,
// and the usable address after it is still tried (through the proxy).
//
// Requirements: T7
func TestProxySkipsAPeerNameAndStillTriesTheAddressAfterIt(t *testing.T) {
	a, b := newPM(t, "alice", true), newPM(t, "bob", true)
	room := group(t, a, b)
	var lookups atomic.Int64
	b.cl.Resolve = func(context.Context, string) ([]netip.Addr, error) {
		lookups.Add(1)
		return nil, errors.New("no dns")
	}
	b.book.Heard(a.node(), []string{"member.example.com:7443"}, time.Now())
	b.book.Failed(a.node(), a.addr, time.Now())
	px := startProxy(t, &testProxy{})
	b.cl.Proxy = mustProxy(t, px, "", "")
	b.cl.Close()
	id := a.send(room, "after the name", false)
	b.mustPull(room, a, node.PullOpts{})
	if !b.holds(room, id) {
		t.Fatal("no message")
	}
	targets, _, _ := px.seen()
	if len(targets) != 1 || targets[0] != a.addr || lookups.Load() != 0 {
		t.Fatalf("proxy saw %v; %d lookups", targets, lookups.Load())
	}
	if !NewFileClient(b.cl).CanDial(a.node()) {
		t.Fatal("CanDial false with a usable address")
	}
}

// The dial-back answer never uses the proxy, even when one is set.
//
// Requirements: T3
func TestProxyIsNotUsedByTheDialBackAnswer(t *testing.T) {
	ida := newID(t)
	addr := serve(t, ida, &countH{}, nil)
	px := startProxy(t, &testProxy{})
	pr := NewProber(newID(t))
	pr.Proxy = mustProxy(t, px, "", "")
	if !pr.Handshake(bg, addr, ida.NodeID()) {
		t.Fatal("handshake failed")
	}
	if targets, _, _ := px.seen(); len(targets) != 0 {
		t.Fatalf("the dial-back went through the proxy: %v", targets)
	}
}

// The proxy forwards to another valid node: the joiner stops at the
// handshake and no request body reaches it.
//
// Requirements: T3, T7
func TestProxyJoinToTheWrongKeyThroughConnectSendsNothing(t *testing.T) {
	ida, idb, idm := newID(t), newID(t), newID(t)
	a, b := machine(t, ida), machine(t, idb)
	h := &joinH{js: node.NewJoinServer(machine(t, idm))}
	addr := serve(t, idm, h, nil)
	room, err := a.CreateRoom(bg, "team")
	if err != nil {
		t.Fatal(err)
	}
	inv, err := a.Invite(bg, room, "", false, []string{addr})
	if err != nil {
		t.Fatal(err)
	}
	px := startProxy(t, &testProxy{})
	jc := NewJoinClient(idb)
	jc.Proxy = mustProxy(t, px, "", "")
	j := node.NewJoiner(b, jc, node.JoinerOpts{Name: "bee", Sleep: noSleep})
	if _, err := j.JoinPreview(bg, inv.Token, false); !errors.Is(err, node.ErrWrongKey) {
		t.Fatalf("got %v, want wrong_key", err)
	}
	if targets, _, _ := px.seen(); len(targets) != 1 {
		t.Fatalf("proxy saw %v", targets)
	}
	if h.bodies.Load() != 0 || h.calls.Load() != 0 {
		t.Fatalf("the wrong node was given %d bodies", h.bodies.Load())
	}
}

// A file is fetched through a fresh tunnel, with no warm connection, and
// the bytes are the author's.
//
// Requirements: L1, T7
func TestProxyFileFetchThroughAFreshTunnelHoldsTheAuthorsBytes(t *testing.T) {
	a, af := newFPM(t, "alice", true)
	b, bf := newFPM(t, "bob", true)
	room := group(t, a, b)
	a.knows(b)
	data := "twenty-nine bytes of content"
	_, sha := sendFile(t, a, af, room, "notes.txt", data)
	b.mustPull(room, a, node.PullOpts{})
	bf.Tick(bg)
	showAll(t, b, room)
	px := startProxy(t, &testProxy{})
	b.cl.Proxy = mustProxy(t, px, "", "")
	b.cl.Close()
	r, err := bf.Fetch(bg, node.FetchOpts{Agent: b.agent, Room: room, SHA384: sha, Wait: 10 * time.Second})
	if err != nil || r.State != node.FetchHere {
		t.Fatalf("fetch %+v %v", r, err)
	}
	if got, _ := os.ReadFile(r.Path); string(got) != data {
		t.Fatalf("copy %q", got)
	}
	targets, up, down := px.seen()
	if len(targets) == 0 || targets[0] != a.addr || bytes.Contains(up, []byte(data)) || bytes.Contains(down, []byte(data)) {
		t.Fatalf("proxy saw %v", targets)
	}
}

// A CONNECT answer that is not HTTP/1.x with a three digit code is refused
// when its first line arrives, not at a deadline; a mapped-IPv6 CIDR in
// NO_PROXY exempts the IPv4 address.
//
// Requirements: T7
func TestProxyBogusStatusLineIsRefusedAtOnceAndMappedCIDRsMatch(t *testing.T) {
	for _, line := range []string{"HTTP/1.bogus 200 OK\r\n\r\n", "SSH-2.0-nope\r\n", "HTTP/1.1 2x0 OK\r\n", "HTTP/2 200\r\n"} {
		ln, _ := net.Listen("tcp", "127.0.0.1:0")
		go func() {
			c, err := ln.Accept()
			if err == nil {
				io.WriteString(c, line) // and then silence
				time.Sleep(3 * time.Second)
				c.Close()
			}
		}()
		d, _ := NewProxyDialer("http://"+ln.Addr().String(), "")
		start := time.Now()
		_, err := d.DialContext(bg, "127.0.0.1:1")
		ln.Close()
		if err == nil || !strings.Contains(err.Error(), "not an HTTP status line") || time.Since(start) > 2*time.Second {
			t.Fatalf("%q: %v after %v", line, err, time.Since(start))
		}
	}
	d, err := NewProxyDialer("http://proxy.example:3128", "::ffff:192.0.2.0/120")
	if err != nil {
		t.Fatal(err)
	}
	if d.Applies("[::ffff:192.0.2.10]:7443") || d.Applies("192.0.2.10:7443") || !d.Applies("192.0.3.10:7443") {
		t.Fatal("mapped CIDR not honoured")
	}
}
