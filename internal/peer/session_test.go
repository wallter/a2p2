package peer

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

// rawLink completes a TLS handshake to addr presenting cert, with no
// session proof, and returns the connection.
func rawLink(t *testing.T, addr string, cert tls.Certificate) *tls.Conn {
	t.Helper()
	raw, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	cfg := linkTLS()
	cfg.Certificates, cfg.InsecureSkipVerify = []tls.Certificate{cert}, true
	c := tls.Client(raw, cfg)
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if err := c.Handshake(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// answer sends hello on c and returns the server's first byte, or -1 if
// the connection closed first.
func answer(c *tls.Conn, hello []byte) int {
	if _, err := c.Write(hello); err != nil {
		return -1
	}
	var b [1]byte
	if _, err := io.ReadFull(c, b[:]); err != nil {
		return -1
	}
	return int(b[0])
}

// serverNode is the node id c's server certificate names.
func serverNode(t *testing.T, c *tls.Conn) string {
	t.Helper()
	k := PeerKey(c.ConnectionState())
	if k == nil {
		t.Fatal("no server identity")
	}
	return k.NodeID()
}

// Someone holding everything ML-DSA of a member (its identity's ML-DSA-87
// half, and so the TLS key and binding of its certificate, which an
// ML-DSA break would give) but not its P-384 key completes the TLS
// handshake as that member and is still refused before any route: its
// session proof has a good ML-DSA half and no good P-384 half. The first
// draft's certificate (the identity's ML-DSA half as the TLS key) gets no
// handshake at all.
//
// Requirements: T2, T7; D75
func TestAPeerHoldingOnlyTheMLDSAHalfCannotPull(t *testing.T) {
	h := &memberH{}
	srv := newID(t)
	addr := serve(t, srv, h, nil)
	victim := h.add(newID(t))
	cert, err := victim.linkCert() // the TLS key and binding, as an ML-DSA break would give them
	if err != nil {
		t.Fatal(err)
	}
	c := rawLink(t, addr, cert)
	sig, err := signSession(c.ConnectionState(), victim, roleClient, serverNode(t, c))
	if err != nil {
		t.Fatal(err)
	}
	clear(sig[core.MLDSASignatureSize:]) // the P-384 half, which needs the key the attacker lacks
	if got := answer(c, append([]byte{helloVersion}, sig...)); got != helloBadProof {
		t.Fatalf("a proof with only the ML-DSA half: answer %d, want %d (bad proof)", got, helloBadProof)
	}
	if _, err := c.Write([]byte("POST " + pathPullV3 + " HTTP/1.1\r\nHost: x\r\n\r\n")); err == nil {
		if n, _ := c.Read(make([]byte, 1)); n > 0 {
			t.Fatal("the connection served a request after a refused proof")
		}
	}
	// The first draft's certificate: the identity's ML-DSA half as the TLS key.
	if _, err := handshake(t, addr, &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true,
		Certificates: []tls.Certificate{componentCert(t, victim)}}); err == nil {
		t.Fatal("a certificate of the identity's ML-DSA half alone completed a handshake")
	}
	// The real member, with both halves, is served.
	if code, err := post(keyClient(t, victim), addr, pathPullV3, string(mustBody(t, opening()))); err != nil || code != 200 {
		t.Fatalf("the member itself: %d %v", code, err)
	}
}

// fakeServer serves TLS with cert and answers every session proof with
// reply(state), then records what the client sends after it until the
// client closes. after waits (5 s at most) until every connection accepted
// so far has ended, then returns what was recorded.
func fakeServer(t *testing.T, cert tls.Certificate, reply func(cs tls.ConnectionState) []byte) (addr string, after func() []byte) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var mu sync.Mutex
	var got []byte
	var conns sync.WaitGroup
	cfg := linkTLS()
	cfg.Certificates, cfg.ClientAuth, cfg.NextProtos = []tls.Certificate{cert}, tls.RequireAnyClientCert, []string{"h2", "http/1.1"}
	go func() {
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			conns.Add(1)
			go func() {
				defer conns.Done()
				defer raw.Close()
				c := tls.Server(raw, cfg)
				_ = c.SetDeadline(time.Now().Add(5 * time.Second))
				if c.Handshake() != nil {
					return
				}
				var hello [helloSize]byte
				if _, err := io.ReadFull(c, hello[:]); err != nil {
					return
				}
				_, _ = c.Write(reply(c.ConnectionState()))
				b, _ := io.ReadAll(c)
				mu.Lock()
				got = append(got, b...)
				mu.Unlock()
			}()
		}
	}()
	return ln.Addr().String(), func() []byte {
		done := make(chan struct{})
		go func() { conns.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("a connection to the fake server did not end within 5 s")
		}
		mu.Lock()
		defer mu.Unlock()
		return bytes.Clone(got)
	}
}

// A server that presents a member's certificate and TLS key but cannot
// prove the identity (a bad proof, a proof of another session, a refusal
// or silence) gets the client's session proof and not one byte more: no
// HTTP request, no room id, no request body. The same client, given the
// real server, pulls.
//
// Requirements: T2; D75
func TestTheClientSendsNothingBeforeTheServerProvedItsSession(t *testing.T) {
	member := newID(t)
	cert, err := member.linkCert()
	if err != nil {
		t.Fatal(err)
	}
	client := newID(t)
	for name, reply := range map[string]func(cs tls.ConnectionState) []byte{
		"a proof with only the ML-DSA half": func(cs tls.ConnectionState) []byte {
			sig, _ := signSession(cs, member, roleServer, client.NodeID())
			clear(sig[core.MLDSASignatureSize:])
			return append([]byte{helloOK}, sig...)
		},
		"the client's own proof reflected": func(cs tls.ConnectionState) []byte {
			sig, _ := signSession(cs, client, roleClient, member.NodeID())
			return append([]byte{helloOK}, sig...)
		},
		"a proof of the member's under the client role": func(cs tls.ConnectionState) []byte {
			sig, _ := signSession(cs, member, roleClient, client.NodeID())
			return append([]byte{helloOK}, sig...)
		},
		"a proof naming another client": func(cs tls.ConnectionState) []byte {
			sig, _ := signSession(cs, member, roleServer, newID(t).NodeID())
			return append([]byte{helloOK}, sig...)
		},
		"a refusal": func(tls.ConnectionState) []byte { return []byte{helloBadProof} },
		"half a proof, then nothing": func(tls.ConnectionState) []byte {
			return append([]byte{helloOK}, make([]byte, 100)...)
		},
	} {
		t.Run(name, func(t *testing.T) {
			addr, after := fakeServer(t, cert, reply)
			book := node.NewAddrBook()
			book.Replace(member.NodeID(), []string{addr}, time.Now())
			cl := NewPullClient(client, book)
			t.Cleanup(cl.Close)
			ctx, cancel := context.WithTimeout(bg, 3*time.Second)
			defer cancel()
			if _, err := cl.Pull(ctx, member.NodeID(), opening()); err == nil {
				t.Fatal("pulled from a server that did not prove its session")
			}
			cl.Close()
			if b := after(); len(b) != 0 {
				t.Fatalf("the client sent %d bytes after the session proof", len(b))
			}
		})
	}
	// The same client and the real server.
	h := &countH{}
	addr := serve(t, member, h, nil)
	book := node.NewAddrBook()
	book.Replace(member.NodeID(), []string{addr}, time.Now())
	cl := NewPullClient(client, book)
	t.Cleanup(cl.Close)
	if _, err := cl.Pull(bg, member.NodeID(), opening()); err != nil {
		t.Fatalf("the real server: %v", err)
	}
	if h.from.Load() != client.NodeID() {
		t.Fatal("the server saw another identity")
	}
}

// A session proof is good for its own TLS session only: one made for
// another connection, under the other role, naming another server, or
// signed by another identity than the certificate's is refused (bad
// proof), and so is a connection that starts with HTTP instead (bad form).
//
// Requirements: T2, T7; D75
func TestAProofFromAnotherSessionIsRefused(t *testing.T) {
	h := &countH{}
	srv := newID(t)
	addr := serve(t, srv, h, nil)
	id := newID(t)
	cert, err := id.linkCert()
	if err != nil {
		t.Fatal(err)
	}
	first := rawLink(t, addr, cert)
	old, err := signSession(first.ConnectionState(), id, roleClient, srv.NodeID())
	if err != nil {
		t.Fatal(err)
	}
	for name, mk := range map[string]func(cs tls.ConnectionState) []byte{
		"another session's proof": func(tls.ConnectionState) []byte { return old },
		"the server's role": func(cs tls.ConnectionState) []byte {
			s, _ := signSession(cs, id, roleServer, srv.NodeID())
			return s
		},
		"naming another server": func(cs tls.ConnectionState) []byte {
			s, _ := signSession(cs, id, roleClient, newID(t).NodeID())
			return s
		},
		"another identity's proof": func(cs tls.ConnectionState) []byte {
			s, _ := signSession(cs, newID(t), roleClient, srv.NodeID())
			return s
		},
		"another domain": func(cs tls.ConnectionState) []byte {
			m, _ := sessionMessage(cs, roleClient, id.NodeID(), srv.NodeID())
			s, _ := id.Key.Sign(bindingDomain, m)
			return s
		},
	} {
		c := rawLink(t, addr, cert)
		if got := answer(c, append([]byte{helloVersion}, mk(c.ConnectionState())...)); got != helloBadProof {
			t.Errorf("%s: answer %d, want %d (bad proof)", name, got, helloBadProof)
		}
	}
	c := rawLink(t, addr, cert)
	if got := answer(c, []byte("GET / HTTP/1.1\r\nHost: x\r\n\r\n")); got != helloBadForm {
		t.Errorf("HTTP without a proof: answer %d, want %d (bad form)", got, helloBadForm)
	}
	// The first connection's own proof is still good on it.
	if got := answer(first, append([]byte{helloVersion}, old...)); got != helloOK {
		t.Fatalf("the proof on its own session: answer %d", got)
	}
	if h.calls.Load() != 0 {
		t.Fatal("a refused connection reached a handler")
	}
}

// The prober reports reached only when the identity proved itself for
// the session: a server holding a member's certificate and TLS key but
// not its identity is not reached.
//
// Requirements: N2; D75
func TestAProbeIsReachedOnlyWithTheSessionProof(t *testing.T) {
	member := newID(t)
	cert, err := member.linkCert()
	if err != nil {
		t.Fatal(err)
	}
	addr, _ := fakeServer(t, cert, func(tls.ConnectionState) []byte { return []byte{helloBadProof} })
	p, err := NewThrowawayProber()
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Probe(bg, member.NodeID(), addr); got.Result == node.ProbeReached {
		t.Fatal("a server without the identity was reached")
	} else if !strings.Contains(got.Detail, "session") {
		t.Errorf("detail %q does not say the session proof failed", got.Detail)
	}
	real := serve(t, member, &countH{}, nil)
	if got := p.Probe(bg, member.NodeID(), real); got.Result != node.ProbeReached {
		t.Fatalf("the real machine: %s %s", got.Result, got.Detail)
	}
}

// BenchmarkSessionProof is one side's cost of the session proof: signing
// its own and verifying the other's (two composite operations).
func BenchmarkSessionProof(b *testing.B) {
	id := &Identity{Key: newTestKey()}
	other := &Identity{Key: newTestKey()}
	m := make([]byte, 1+2*core.NodeIDSize+exporterSize)
	sig, _ := other.Key.Sign(sessionDomain, m)
	for b.Loop() {
		if _, err := id.Key.Sign(sessionDomain, m); err != nil {
			b.Fatal(err)
		}
		if !other.Key.Public().Verify(sessionDomain, m, sig) {
			b.Fatal("verify")
		}
	}
}

// BenchmarkNewLink is a new connection to a real server: the TCP connect,
// the TLS handshake (with the binding checks) and, with "proof", the
// session proof's round trip; on loopback, so it shows the computation.
func BenchmarkNewLink(b *testing.B) {
	srv := &Identity{Key: newTestKey()}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	ctx, cancel := context.WithCancel(bg)
	defer cancel()
	go func() { _ = Serve(ctx, ln, srv, &countH{}) }()
	addr := ln.Addr().String()
	id := &Identity{Key: newTestKey()}
	cert, err := id.linkCert()
	if err != nil {
		b.Fatal(err)
	}
	for _, proof := range []bool{false, true} {
		name := "handshake"
		if proof {
			name = "handshake+proof"
		}
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				raw, err := net.Dial("tcp", addr)
				if err != nil {
					b.Fatal(err)
				}
				cfg := clientTLS(cert, func(raw [][]byte) error { _, err := certNode(raw); return err })
				c := tls.Client(raw, cfg)
				if proof {
					err = dialLink(bg, c, id)
				} else {
					err = c.Handshake()
				}
				if err != nil {
					b.Fatal(err)
				}
				c.Close()
			}
		})
	}
}

// slowH answers pulls as countH does, a little later.
type slowH struct{ countH }

func (h *slowH) Serve(ctx context.Context, from string, q *node.PullRequest) (*node.PullResponse, error) {
	time.Sleep(100 * time.Millisecond)
	return h.countH.Serve(ctx, from, q)
}

// countLn counts the connections a listener accepts.
type countLn struct {
	net.Listener
	n *atomic.Int64
}

func (l countLn) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err == nil {
		l.n.Add(1)
	}
	return c, err
}

// With the session proof run by the client's own dial, pulls still use
// HTTP/2: pulls to one peer at once share the one proven connection.
//
// Requirements: L1; PROTOCOL 4.6
func TestPullsAtOnceShareOneProvenConnection(t *testing.T) {
	var n atomic.Int64
	srv := newID(t)
	addr := serve(t, srv, &slowH{}, func(ln net.Listener) net.Listener { return countLn{ln, &n} })
	book := node.NewAddrBook()
	book.Replace(srv.NodeID(), []string{addr}, time.Now())
	cl := NewPullClient(newID(t), book)
	t.Cleanup(cl.Close)
	if _, err := cl.Pull(bg, srv.NodeID(), opening()); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if _, err := cl.Pull(bg, srv.NodeID(), opening()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got := n.Load(); got != 1 {
		t.Fatalf("five pulls, four at once, took %d connections; HTTP/2 shares one", got)
	}
}

// A joiner pinned to the admin's machine sends its join request (and so
// the invite's secret) only after the server proved its identity: a
// server with the admin's certificate and TLS key but a bad proof gets
// the joiner's session proof and no HTTP byte.
//
// Requirements: T2; D75
func TestAJoinerSendsNoSecretBeforeTheServerProvedItsSession(t *testing.T) {
	admin := newID(t)
	cert, err := admin.linkCert()
	if err != nil {
		t.Fatal(err)
	}
	joiner := newID(t)
	addr, after := fakeServer(t, cert, func(cs tls.ConnectionState) []byte {
		sig, _ := signSession(cs, admin, roleServer, joiner.NodeID())
		clear(sig[core.MLDSASignatureSize:]) // the ML-DSA half alone
		return append([]byte{helloOK}, sig...)
	})
	jc := NewJoinClient(joiner)
	pin := func(got string) error {
		if got != admin.NodeID() {
			return errors.New("not the admin")
		}
		return nil
	}
	if _, err := jc.Join(bg, []string{addr}, pin, []byte(`{"secret":"must not leave"}`)); err == nil {
		t.Fatal("joined through a server that did not prove its session")
	}
	if b := after(); len(b) != 0 {
		t.Fatalf("the joiner sent %d bytes after the session proof", len(b))
	}
}
