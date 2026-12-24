package peer

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/wire"
)

type dbH struct {
	*pullH
	db *node.DialBackServer
}

func (h dbH) MayAsk(from string) *wire.PullError { return h.db.MayAsk(from) }

func (h dbH) DialBack(ctx context.Context, from, source string, q *wire.DialBackRequest) (*wire.DialBackResponse, *wire.PullError) {
	return h.db.DialBack(ctx, from, source, q)
}

func dialBackPair(t *testing.T) (a, b *pm) {
	t.Helper()
	a, b = newPM(t, "a", true), newPM(t, "b", true)
	group(t, a, b)
	addr := serve(t, a.id, dbH{a.h, loopbackDialBack(a)}, nil)
	b.book.Keep(func(n string) bool { return n != a.node() })
	b.book.Replace(a.node(), []string{addr}, time.Now())
	return a, b
}

func silent(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var held []net.Conn
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			held = append(held, c)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range held {
			c.Close()
		}
	})
	return ln.Addr().String()
}

func closedPort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	return addr
}

func TestDialBackOverTLSReachesOnlyTheAskersOwnKey(t *testing.T) {
	a, b := dialBackPair(t)
	other := newPM(t, "x", true)
	defer func(d time.Duration) { wire.DialBackTimeout = d }(wire.DialBackTimeout)
	wire.DialBackTimeout = time.Second
	asked := []string{other.addr, b.addr, closedPort(t), silent(t)}
	start := time.Now()
	got, err := b.cl.DialBack(bg, a.node(), asked)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Reached, []string{b.addr}) {
		t.Fatalf("reached %v, want only %s", got.Reached, b.addr)
	}
	if got.Saw != "127.0.0.1" {
		t.Fatalf("saw %q", got.Saw)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("took %s with a 1 s dial-back timeout", d)
	}
	if n := other.h.calls.Load(); n != 0 {
		t.Fatalf("the other key's machine got %d requests", n)
	}
	if n := b.h.calls.Load() + b.h.pulls.Load(); n != 0 {
		t.Fatalf("the asker got %d requests from the dial-back", n)
	}
}

func TestDialBackOverTLSRefusesNonMembersLimitsRateAndOldMachinesSay404(t *testing.T) {
	t.Parallel()
	a, b := dialBackPair(t)
	stranger := newPM(t, "s", true)
	stranger.book.Replace(a.node(), b.book.Addrs(a.node()), time.Now())
	var pe *wire.PullError
	if _, err := stranger.cl.DialBack(bg, a.node(), []string{stranger.addr}); !errors.As(err, &pe) || pe.Status != 403 {
		t.Fatalf("stranger: %v", err)
	}
	for i := range 4 {
		if _, err := b.cl.DialBack(bg, a.node(), []string{b.addr}); err != nil {
			t.Fatalf("request %d: %v", i+1, err)
		}
	}
	_, err := b.cl.DialBack(bg, a.node(), []string{b.addr})
	if !errors.As(err, &pe) || pe.Status != 429 || pe.Code != wire.CodeRateLimited || pe.RetryAfter < time.Minute {
		t.Fatalf("over the limit: %v", err)
	}

	b.book.Keep(func(n string) bool { return n != a.node() })
	b.book.Replace(a.node(), []string{a.addr}, time.Now())
	_, err = b.cl.DialBack(bg, a.node(), []string{b.addr})
	if !errors.As(err, &pe) || pe.Status != 404 {
		t.Fatalf("old machine: %v", err)
	}
}

func TestProbeOutcomesOverRealSockets(t *testing.T) {
	defer func(d time.Duration) { probeTLSTimeout = d }(probeTLSTimeout)
	probeTLSTimeout = 2 * time.Second
	a := newPM(t, "a", true)
	p := NewProber(newID(t))
	https := httptest.NewTLSServer(nil)
	defer https.Close()
	for _, c := range []struct {
		addr, key, want string
	}{
		{a.addr, a.node(), wire.ProbeReached},
		{a.addr, newID(t).NodeID(), wire.ProbeWrongKey},
		{closedPort(t), a.node(), wire.ProbeRefused},
		{silent(t), a.node(), wire.ProbeTimeout},
		{strings.TrimPrefix(https.URL, "https://"), a.node(), wire.ProbeNotA2P2},
	} {
		got := p.Probe(bg, c.key, c.addr)
		if got.Result != c.want {
			t.Errorf("%s: %+v, want %s", c.addr, got, c.want)
		}
		if c.want == wire.ProbeReached || c.want == wire.ProbeWrongKey {
			if got.Node != a.node() {
				t.Errorf("%s: answered by %s", c.addr, core.ShortNode(got.Node))
			}
		}
	}
	if n := a.h.calls.Load() + a.h.pulls.Load(); n != 0 {
		t.Fatalf("probes made %d requests", n)
	}

	tp, err := NewThrowawayProber()
	if err != nil {
		t.Fatal(err)
	}
	if got := tp.ProbeWith(bg, a.addr, nil); got.Result != wire.ProbeReached || got.Node != a.node() {
		t.Fatalf("throwaway: %+v", got)
	}
}

func TestReachOverTLSIsYesThenNoWhenTheListenerGoes(t *testing.T) {
	a, b := dialBackPair(t)
	defer func(d time.Duration) { wire.DialBackTimeout = d }(wire.DialBackTimeout)
	wire.DialBackTimeout = time.Second
	addrs := []string{b.addr}
	r := node.NewReacher(b.cl, node.ReachOpts{Members: func() []string { return []string{a.node()} },
		Book: b.book, Addrs: func() []string { return addrs }})
	if got := r.Check(bg, []string{a.node()}, true); got.State != node.ReachYes {
		t.Fatalf("listening: %+v", got)
	}
	addrs = []string{closedPort(t)}
	if got := r.Check(bg, []string{a.node()}, true); got.State != node.ReachNo {
		t.Fatalf("not listening: %+v", got)
	}
}

func TestOverTLSAnAddressCountsAsReachedOnlyWhereTheAskersKeyAnswersAndIPv6Works(t *testing.T) {
	a, b := dialBackPair(t)
	defer func(d time.Duration) { wire.DialBackTimeout = d }(wire.DialBackTimeout)

	wire.DialBackTimeout = atLeast(time.Second, 20, linkTime(t))
	second := serve(t, b.id, b.h, nil)
	other := newPM(t, "x", true)
	addrs := []string{second, other.addr}
	v6 := ""
	if l6, err := net.Listen("tcp6", "[::1]:0"); err == nil {
		ctx, cancel := context.WithCancel(bg)
		done := make(chan error, 1)
		go func() { done <- Serve(ctx, l6, b.id, b.h) }()
		t.Cleanup(func() { cancel(); <-done })
		v6 = l6.Addr().String()
		addrs = append(addrs, v6)
	}
	addrs = append(addrs, b.addr)
	r := node.NewReacher(b.cl, node.ReachOpts{Members: func() []string { return []string{a.node()} }, Book: b.book,
		Addrs: func() []string { return addrs }})
	got := r.Check(bg, []string{a.node()}, true)
	if !slices.Equal(got.Reached, []string{second}) {
		t.Fatalf("reached %v, want only %s", got.Reached, second)
	}

	if !slices.Equal(got.NotTried, []string{b.addr}) {
		t.Fatalf("not tried %v, want %s past the second port", got.NotTried, b.addr)
	}
	if v6 == "" {
		return
	}

	if !slices.Contains(got.NotChecked, "not checked: no member reachable over IPv6") {
		t.Fatalf("not checked %v", got.NotChecked)
	}
	l6, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(bg)
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, l6, a.id, dbH{a.h, loopbackDialBack(a)}) }()
	t.Cleanup(func() { cancel(); <-done })
	b.book.Replace(a.node(), append(b.book.Addrs(a.node()), l6.Addr().String()), time.Now())
	got = r.Check(bg, []string{a.node()}, true)
	if !slices.Equal(got.Reached, []string{second, v6}) || len(got.NotChecked) != 0 {
		t.Fatalf("reached %v, not checked %v, once asked over IPv6", got.Reached, got.NotChecked)
	}
}

func TestAProbeShowsOnlyAThrowawayCertificateAndNoneToAWrongKey(t *testing.T) {
	t.Parallel()
	srvID := newID(t)
	cert, err := selfSigned(srvID)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var shown []string
	requests := 0
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert},
		NextProtos: []string{"h2"}, ClientAuth: tls.RequireAnyClientCert,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			n, err := certNode(raw)
			mu.Lock()
			shown = append(shown, n)
			mu.Unlock()
			return err
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				if c.(*tls.Conn).Handshake() != nil {
					return
				}
				if _, err := serverHello(c.(*tls.Conn), srvID); err != nil {
					return
				}
				buf := make([]byte, 1)
				if n, _ := c.Read(buf); n > 0 {
					mu.Lock()
					requests++
					mu.Unlock()
				}
			}()
		}
	}()
	machine := newID(t)
	tp, err := NewThrowawayProber()
	if err != nil {
		t.Fatal(err)
	}
	if got := tp.ProbeWith(bg, ln.Addr().String(), nil); got.Result != wire.ProbeReached {
		t.Fatalf("throwaway: %+v", got)
	}
	wrong := func(string) error { return errors.New("not the invite's key") }
	if got := tp.ProbeWith(bg, ln.Addr().String(), wrong); got.Result != wire.ProbeWrongKey ||
		!strings.Contains(got.Detail, "certificate key mismatch") {
		t.Fatalf("wrong key: %+v", got)
	}

	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		mu.Lock()
		n := len(shown)
		mu.Unlock()
		if n >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the server was shown no certificate")
		}
	}
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(shown) != 1 || shown[0] == machine.NodeID() || shown[0] == srvID.NodeID() || requests != 0 {
		t.Fatalf("certificates shown %v (machine %s), requests %d", shown, core.ShortNode(machine.NodeID()), requests)
	}
}

func loopbackDialBack(a *pm) *node.DialBackServer {
	s := node.NewDialBackServer(a.r, NewProber(a.id))
	s.LoopbackForTests = true
	return s
}
