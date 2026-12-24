package peer

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
)

func warm(t *testing.T, addr string, id *Identity) {
	t.Helper()
	c := keyClient(t, id)
	if code, err := post(c, addr, pathPullV3, string(mustBody(t, opening()))); err != nil || code != http.StatusOK {
		t.Fatalf("a member before the flood: %d %v", code, err)
	}
	c.CloseIdleConnections()
}

func served(t *testing.T, addr string, id *Identity) bool {
	t.Helper()
	c := keyClient(t, id)
	c.Timeout = time.Second
	code, err := post(c, addr, pathPullV3, string(mustBody(t, opening())))
	c.CloseIdleConnections()
	return err == nil && code == http.StatusOK
}

func TestAStrangerInTheSameSlash56CannotKeepAKnownMemberOut(t *testing.T) {
	set(t, &maxPerSource, 8)
	set(t, &maxPerSlash56, 3)
	set(t, &handshakeTimeout, 10*time.Second)
	h := &memberH{}
	addrs := serveFrom(t, newID(t), h, "2001:db8:0:1::1", "2001:db8:0:2::1")
	member, stranger := addrs[0], addrs[1]
	id := h.add(newID(t))
	warm(t, member, id)
	held := holdMany(t, stranger, maxPerSource, false)
	if n := kept(held); n != maxPerSlash56 {
		t.Fatalf("the stranger holds %d slots, the test needs the /56's %d", n, maxPerSlash56)
	}
	for i := 0; i < 2; i++ {
		if !served(t, member, id) {
			t.Fatalf("a known member's new connection %d was refused while a neighbour filled its /56", i)
		}
	}
}

func TestOneKnownSourceHoldsAtMostItsShareOfTheKeptHandshakeSlots(t *testing.T) {
	set(t, &maxPendingConns, 4)
	set(t, &maxPerSource, 4)
	set(t, &maxKnownPending, 4)
	set(t, &maxKnownPerGroup, 2)
	set(t, &handshakeTimeout, 10*time.Second)
	h := &memberH{}
	addrs := serveFrom(t, newID(t), h, "198.51.100.1", "198.51.100.2", "198.51.100.3")
	x, y, z := addrs[0], addrs[1], addrs[2]
	mx, my := h.add(newID(t)), h.add(newID(t))
	warm(t, x, mx)
	warm(t, y, my)
	if n := kept(holdMany(t, z, maxPerSource, false)); n != maxPendingConns {
		t.Fatalf("the flood holds %d shared slots, the test needs all %d", n, maxPendingConns)
	}
	if n := kept(holdMany(t, x, 3*maxKnownPending, false)); n != maxKnownPerGroup {
		t.Fatalf("a host at a known address holds %d kept slots, its share is %d", n, maxKnownPerGroup)
	}
	if !served(t, y, my) {
		t.Fatal("a known member elsewhere was refused while one known address held its share")
	}
}

func TestAKeyThatSharesNoRoomInAKeptSlotMakesItsSourceUnknown(t *testing.T) {
	set(t, &maxPendingConns, 4)
	set(t, &maxPerSource, 4)
	set(t, &handshakeTimeout, 10*time.Second)
	h := &memberH{}
	addrs := serveFrom(t, newID(t), h, "198.51.100.1", "198.51.100.2", "198.51.100.3")
	x, y, z := addrs[0], addrs[1], addrs[2]
	mx, my := h.add(newID(t)), h.add(newID(t))
	warm(t, x, mx)
	warm(t, y, my)
	if n := kept(holdMany(t, z, maxPerSource, false)); n != maxPendingConns {
		t.Fatalf("the flood holds %d shared slots, the test needs all %d", n, maxPendingConns)
	}
	if c := holdTLS(t, x); c != nil && open(c) {
		t.Fatal("a key that shares no room was kept in a slot kept for members' sources")
	}
	if n := kept(holdMany(t, x, maxKnownPerGroup, false)); n != 0 {
		t.Fatalf("after a stranger's key there, the address still holds %d kept slots", n)
	}
	if !served(t, y, my) {
		t.Fatal("a known member elsewhere was refused")
	}
}

type slowMemberH struct {
	*memberH
	slow    string
	release chan struct{}
}

func (h slowMemberH) SharesRoom(n string) bool {
	if n == h.slow {
		<-h.release
	}
	return h.memberH.SharesRoom(n)
}

func TestASlowMembershipLookupIsCutAtTheHandshakeDeadline(t *testing.T) {

	set(t, &handshakeTimeout, atLeast(300*time.Millisecond, 10, linkTime(t)))
	set(t, &maxPendingConns, 1)
	set(t, &maxKnownPending, 0)
	slow := newID(t)
	h := slowMemberH{memberH: &memberH{}, slow: slow.NodeID(), release: make(chan struct{})}
	h.add(slow)
	addrs := serveFrom(t, newID(t), h, "198.51.100.7", "203.0.113.5")
	t.Cleanup(func() { close(h.release) })
	c := holdKey(t, addrs[0], slow)
	time.Sleep(3 * handshakeTimeout)
	if open(c) {
		t.Fatal("a connection whose lookup never finished was kept past the handshake deadline")
	}
	if !served(t, addrs[1], h.add(newID(t))) {
		t.Fatal("a member was refused after the stuck lookup's deadline")
	}
}

type brokenLn struct {
	net.Listener
	first  atomic.Bool
	broken chan struct{}
}

func (l *brokenLn) Accept() (net.Conn, error) {
	if !l.first.Swap(true) {
		return l.Listener.Accept()
	}
	<-l.broken
	return nil, errors.New("the listener broke")
}

func TestAFailedListenerClosesTheConnectionsItAccepted(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	bl := &brokenLn{Listener: ln, broken: make(chan struct{})}
	t.Cleanup(func() { ln.Close() })
	h := &memberH{}
	ctx, cancel := context.WithCancel(bg)
	t.Cleanup(cancel)
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, bl, newID(t), h) }()
	c := holdKey(t, ln.Addr().String(), h.add(newID(t)))
	br := bufio.NewReader(c)
	if r := do(t, c, br, string(mustBody(t, opening()))); r.StatusCode != http.StatusOK {
		t.Fatalf("before the failure: %d", r.StatusCode)
	}
	close(bl.broken)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Serve returned no error for a broken listener")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after the listener broke")
	}
	_ = c.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := br.ReadByte(); err == nil || isTimeout(err) {
		t.Fatalf("a connection was kept after the listener broke: %v", err)
	}
}

func testConn(t *testing.T, pool connPool, member func(string) bool) *limitConn {
	t.Helper()
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	l := &limitListener{member: member, perKey: map[string]int{}, per: map[string]int{}, knownPer: map[string]int{},
		recent: addrbook.NewRecent[time.Time](4)}
	k := newTestKey().Public()
	c := &limitConn{Conn: a, l: l, srcs: sourceCounts("198.51.100.7:1"), key: k.NodeID(), proven: k, pool: pool}
	switch pool {
	case poolMember:
		l.members, l.perKey[k.NodeID()] = 1, 1
	case poolStranger:
		l.strangers, l.per["198.51.100.7"] = 1, 1
	}
	return c
}

func TestAMemberRemovedAndAddedBackKeepsItsConnection(t *testing.T) {
	set(t, &strangerLife, 200*time.Millisecond)
	var in atomic.Bool
	in.Store(true)
	c := testConn(t, poolMember, func(string) bool { return in.Load() })
	if c.classify() {
		t.Fatal("a member's request was served as a stranger's")
	}
	in.Store(false)
	if !c.classify() {
		t.Fatal("a removed key's request was served as a member's")
	}
	in.Store(true)
	if c.classify() {
		t.Fatal("a key added back was served as a stranger's")
	}
	time.Sleep(3 * strangerLife)
	c.mu.Lock()
	pool := c.pool
	c.mu.Unlock()
	if pool == poolClosed {
		t.Fatal("the connection of a key added back was cut at the stranger's life")
	}
}

func TestAStrangersConnectionServesOneRequestAtATime(t *testing.T) {
	t.Parallel()
	cert, err := selfSigned(newID(t))
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		pool connPool
		want int
	}{{"stranger", poolStranger, http.StatusTooManyRequests}, {"member", poolMember, http.StatusOK}} {
		t.Run(tc.name, func(t *testing.T) {
			lc := testConn(t, tc.pool, func(string) bool { return tc.pool == poolMember })
			entered, block := make(chan struct{}, 4), make(chan struct{})
			g := guard(newLimiters(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				entered <- struct{}{}
				<-block
			}), nil)
			var read atomic.Int64
			req := func() *http.Request {
				r := httptest.NewRequest(http.MethodPost, "/p/v3/other", &countReader{r: strings.NewReader("body"), n: &read})
				r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}}
				return r.WithContext(context.WithValue(r.Context(), connKey{}, lc))
			}
			var wg sync.WaitGroup
			wg.Go(func() { g.ServeHTTP(httptest.NewRecorder(), req()) })
			<-entered
			w := httptest.NewRecorder()
			second := make(chan struct{})
			go func() { g.ServeHTTP(w, req()); close(second) }()
			select {
			case <-entered:
			case <-second:
			case <-time.After(2 * time.Second):
				t.Fatal("the second request neither ran nor was refused")
			}
			close(block)
			<-second
			wg.Wait()
			if w.Code != tc.want {
				t.Fatalf("a second request at once on a %s's connection: %d, want %d", tc.name, w.Code, tc.want)
			}
			if tc.pool == poolStranger && read.Load() != 0 {
				t.Fatal("a refused request's body was read")
			}
		})
	}
}
