package peer

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type multiLn struct {
	lns  []net.Listener
	ch   chan net.Conn
	done chan struct{}
	once sync.Once
}

type fromConn struct {
	net.Conn
	ip net.IP
}

func (c fromConn) RemoteAddr() net.Addr {
	port := 0
	if a, ok := c.Conn.RemoteAddr().(*net.TCPAddr); ok {
		port = a.Port
	}
	return &net.TCPAddr{IP: c.ip, Port: port}
}

func (m *multiLn) Accept() (net.Conn, error) {
	select {
	case c := <-m.ch:
		return c, nil
	case <-m.done:
		return nil, net.ErrClosed
	}
}

func (m *multiLn) Close() error {
	m.once.Do(func() {
		close(m.done)
		for _, l := range m.lns {
			l.Close()
		}
	})
	return nil
}

func (m *multiLn) Addr() net.Addr { return m.lns[0].Addr() }

func serveFrom(t *testing.T, id *Identity, h Handler, labels ...string) []string {
	t.Helper()
	m := &multiLn{ch: make(chan net.Conn), done: make(chan struct{})}
	var addrs []string
	for _, label := range labels {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		m.lns = append(m.lns, ln)
		addrs = append(addrs, ln.Addr().String())
		ip := net.ParseIP(label)
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				select {
				case m.ch <- fromConn{Conn: c, ip: ip}:
				case <-m.done:
					c.Close()
					return
				}
			}
		}()
	}
	ctx, cancel := context.WithCancel(bg)
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, m, id, h) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	return addrs
}

type memberH struct {
	countH
	members sync.Map
}

func (h *memberH) SharesRoom(n string) bool { _, ok := h.members.Load(n); return ok }

func (h *memberH) add(id *Identity) *Identity { h.members.Store(id.NodeID(), true); return id }

func keyClient(t *testing.T, id *Identity) *http.Client {
	t.Helper()
	return linkClient(t, id, false)
}

func h2KeyClient(t *testing.T, id *Identity) *http.Client {
	t.Helper()
	return linkClient(t, id, true)
}

func linkClient(t *testing.T, id *Identity, h2 bool) *http.Client {
	t.Helper()
	cert, err := id.linkCert()
	if err != nil {
		t.Fatal(err)
	}
	cfg := clientTLS(cert, func(raw [][]byte) error { _, err := certNode(raw); return err })
	protos := new(http.Protocols)
	if h2 {
		protos.SetHTTP2(true)
		cfg.NextProtos = []string{"h2"}
	} else {
		protos.SetHTTP1(true)
		cfg.NextProtos = []string{"http/1.1"}
	}
	tr := &http.Transport{Protocols: protos, TLSClientConfig: cfg,
		DialTLSContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			raw, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			tc := tls.Client(raw, cfg.Clone())
			if err := dialLink(ctx, tc, id); err != nil {
				return nil, err
			}
			return tc, nil
		}}
	t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Timeout: 5 * time.Second, Transport: tr}
}

func open(c net.Conn) bool {
	_ = c.SetReadDeadline(time.Now().Add(750 * time.Millisecond))
	_, err := c.Read(make([]byte, 1))
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func holdTLS(t *testing.T, addr string) net.Conn {
	t.Helper()
	id := newID(t)
	cert, err := id.linkCert()
	if err != nil {
		t.Fatal(err)
	}
	cfg := linkTLS()
	cfg.Certificates, cfg.InsecureSkipVerify = []tls.Certificate{cert}, true
	raw, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Logf("holdTLS: %v", err)
		return nil
	}
	c := tls.Client(raw, cfg)

	ctx, cancel := context.WithTimeout(context.Background(), max(5*time.Second, handshakeTimeout))
	defer cancel()
	if err := dialLink(ctx, c, id); err != nil {
		t.Logf("holdTLS: %v", err)
		return nil
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func holdMany(t *testing.T, addr string, n int, handshake bool) []net.Conn {
	t.Helper()
	var mu sync.Mutex
	var out []net.Conn
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Go(func() {
			var c net.Conn
			if handshake {
				c = holdTLS(t, addr)
			} else if d, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
				t.Cleanup(func() { d.Close() })
				c = d
			}
			if c != nil {
				mu.Lock()
				out = append(out, c)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return out
}

func kept(cs []net.Conn) int {
	var n atomic.Int64
	var wg sync.WaitGroup
	for _, c := range cs {
		wg.Go(func() {
			if open(c) {
				n.Add(1)
			}
		})
	}
	wg.Wait()
	return int(n.Load())
}

func TestOneSourceCannotHoldAllInboundSlots(t *testing.T) {
	set(t, &maxConns, 6)
	set(t, &maxPendingConns, 6)
	set(t, &maxStrangerConns, 6)
	set(t, &maxPerSource, 3)
	set(t, &strangerLife, time.Minute)
	h := &memberH{}
	addrs := serveFrom(t, newID(t), h, "198.51.100.7", "203.0.113.5")
	attacker, member := addrs[0], addrs[1]
	held := holdMany(t, attacker, 2*maxConns, true)
	held = append(held, holdMany(t, attacker, 2*maxConns, false)...)
	c := keyClient(t, h.add(newID(t)))
	c.Timeout = time.Second
	if code, err := post(c, member, pathPullV3, string(mustBody(t, opening()))); err != nil || code != http.StatusOK {
		t.Fatalf("a member was not served while one source held what it could: %d %v", code, err)
	}
	if n := kept(held); n != maxPerSource {
		t.Errorf("one source holds %d connections, its share is %d", n, maxPerSource)
	}
}

func TestStrangersFromManySourcesCannotTakeMembersSlots(t *testing.T) {
	set(t, &maxConns, 4)
	set(t, &maxPendingConns, 16)
	set(t, &maxStrangerConns, 4)
	set(t, &maxPerSource, 8)
	set(t, &strangerLife, time.Minute)

	lt := linkTime(t)
	set(t, &handshakeTimeout, atLeast(handshakeTimeout, 2*maxPerSource, lt))
	h := &memberH{}
	addrs := serveFrom(t, newID(t), h, "198.51.100.1", "198.51.100.2", "198.51.100.3", "198.51.100.4", "203.0.113.5")
	var held []net.Conn
	for _, a := range addrs[:4] {
		held = append(held, holdMany(t, a, maxPerSource, true)...)
	}
	for i := 0; i < maxConns; i++ {
		c := keyClient(t, h.add(newID(t)))
		c.Timeout = atLeast(time.Second, 10, lt)
		if code, err := post(c, addrs[4], pathPullV3, string(mustBody(t, opening()))); err != nil || code != http.StatusOK {
			t.Fatalf("member %d was not served while strangers held their pool: %d %v", i, code, err)
		}
	}
	if n := kept(held); n != maxStrangerConns {
		t.Errorf("%d stranger connections held, the pool is %d", n, maxStrangerConns)
	}
}

func TestAKeyThatSharesNoRoomIsDisconnectedAfterItsAnswer(t *testing.T) {
	t.Parallel()
	h := &memberH{}
	addr := serveFrom(t, newID(t), h, "198.51.100.7")[0]
	body := string(mustBody(t, opening()))
	reused := func(c *http.Client) []bool {
		var out []bool
		for i := 0; i < 2; i++ {
			var got bool
			ctx := httptrace.WithClientTrace(bg, &httptrace.ClientTrace{GotConn: func(ci httptrace.GotConnInfo) { got = ci.Reused }})
			req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+addr+pathPullV3, strings.NewReader(body))
			resp, err := c.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			time.Sleep(50 * time.Millisecond)
			out = append(out, got)
		}
		return out
	}
	for name, mk := range map[string]func(*testing.T, *Identity) *http.Client{"HTTP/1.1": keyClient, "HTTP/2": h2KeyClient} {
		if r := reused(mk(t, newID(t))); r[1] {
			t.Errorf("%s: a stranger's connection was kept for a second request", name)
		}
		if r := reused(mk(t, h.add(newID(t)))); !r[1] {
			t.Errorf("%s: a member's connection was not kept", name)
		}
	}
}

func TestAConnectionThatNeverHandshakesIsClosedAtTheDeadline(t *testing.T) {
	set(t, &handshakeTimeout, 200*time.Millisecond)
	addr := serveFrom(t, newID(t), &memberH{}, "198.51.100.7")[0]
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	start := time.Now()
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err == nil || time.Since(start) > 2*time.Second {
		t.Fatalf("closed after %s: %v", time.Since(start), err)
	}
}

func TestRateLimiterFullOfStrangersStillServesMembers(t *testing.T) {
	set(t, &rateMaxKeys, 4)
	set(t, &ratePerSec, 1e-6)
	set(t, &pullRatePerSec, 1e-6)
	h := &memberH{}
	addr := serveFrom(t, newID(t), h, "198.51.100.7")[0]
	body := string(mustBody(t, opening()))
	refused := 0
	for i := 0; i < 3*rateMaxKeys; i++ {
		if code, err := post(keyClient(t, newID(t)), addr, pathPullV3, body); err == nil && code == http.StatusTooManyRequests {
			refused++
		}
	}
	if refused == 0 {
		t.Fatal("the strangers' table never filled")
	}
	if code, err := post(keyClient(t, h.add(newID(t))), addr, pathPullV3, body); err != nil || code != http.StatusOK {
		t.Fatalf("a member was refused while strangers filled their table: %d %v", code, err)
	}
}

type alertBlockConn struct {
	net.Conn
	release chan struct{}
	armed   *atomic.Bool
	closed  atomic.Bool
}

func (c *alertBlockConn) Write(b []byte) (int, error) {
	if c.armed.Load() {
		<-c.release
	}
	return c.Conn.Write(b)
}

func (c *alertBlockConn) Close() error {
	c.closed.Store(true)
	return c.Conn.Close()
}

type alertBlockLn struct {
	net.Listener
	release chan struct{}
	armed   *atomic.Bool
	conns   chan *alertBlockConn
}

func (l *alertBlockLn) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	b := &alertBlockConn{Conn: c, release: l.release, armed: l.armed}
	l.conns <- b
	return b, nil
}

type armOnLookupH struct {
	memberH
	armed *atomic.Bool
}

func (h *armOnLookupH) SharesRoom(n string) bool {
	h.armed.Store(true)
	return h.memberH.SharesRoom(n)
}

func TestARefusedConnectionIsClosedWithoutWritingAnAlert(t *testing.T) {
	set(t, &maxStrangerConns, 0)
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	armed := new(atomic.Bool)
	ln := &alertBlockLn{Listener: raw, release: make(chan struct{}), armed: armed, conns: make(chan *alertBlockConn, 4)}
	ctx, cancel := context.WithCancel(bg)
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, ln, newID(t), &armOnLookupH{armed: armed}) }()
	t.Cleanup(func() {
		close(ln.release)
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	c := holdTLS(t, raw.Addr().String())
	if c == nil {
		t.Fatal("the client's handshake failed")
	}
	srv := <-ln.conns
	deadline := time.Now().Add(time.Second)
	for !srv.closed.Load() {
		if time.Now().After(deadline) {
			t.Fatal("the refused connection was not closed within a second: a write of an alert holds it")
		}
		time.Sleep(5 * time.Millisecond)
	}

	_ = c.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := c.Read(make([]byte, 1)); !closedBeforeAnswer(err) {
		t.Fatalf("the refused client saw %v, not a closed connection", err)
	}
}
