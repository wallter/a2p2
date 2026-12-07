package peer

import (
	"crypto/tls"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

// junk opens a connection to addr, sends bytes that are no TLS
// handshake and waits for the server to close it.
func junk(t *testing.T, addr string) {
	t.Helper()
	c, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, _ = c.Write([]byte("GET / HTTP/1.0\r\n\r\n"))
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, _ = c.Read(make([]byte, 1024))
}

// A source that fails handshakes over and over spends its budget and is
// then closed before any TLS work, while another source, and a member
// behind the same kind of address, still connect.
//
// Requirements: N1; PROTOCOL 4.6
func TestFailedHandshakesFromOneSourceAreThrottledAndAnotherSourceStillConnects(t *testing.T) {
	start := time.Now()
	var shift atomic.Int64
	set(t, &failClock, func() time.Time { return start.Add(time.Duration(shift.Load())) })
	set(t, &failBurst, 3.0)
	set(t, &failPerSec, 1.0)
	h := &memberH{}
	addrs := serveFrom(t, newID(t), h, "198.51.100.1", "198.51.100.2")
	bad, other := addrs[0], addrs[1]
	id := h.add(newID(t))
	if !served(t, bad, id) {
		t.Fatal("a member was refused before any failure")
	}
	for i := 0; i < 3; i++ {
		junk(t, bad)
	}
	if served(t, bad, id) {
		t.Fatal("a source that spent its failed-handshake budget still got a handshake")
	}
	if !served(t, other, id) {
		t.Fatal("another source was refused because of the first one's failures")
	}
	shift.Add(int64(5 * time.Second)) // the bucket refills
	if !served(t, bad, id) {
		t.Fatal("the source was still refused after its budget refilled")
	}
}

// Connections that complete are never charged: many of them from one
// address, as machines behind one corporate NAT make, pass a budget of
// two failures.
//
// Requirements: N1; PROTOCOL 4.6
func TestSuccessfulConnectionsAreNeverThrottled(t *testing.T) {
	set(t, &failClock, func() time.Time { return time.Unix(1e9, 0) })
	set(t, &failBurst, 2.0)
	set(t, &failPerSec, 0.001)
	set(t, &failAllBurst, 2.0)
	set(t, &failAllPerSec, 0.001)
	h := &memberH{}
	addrs := serveFrom(t, newID(t), h, "198.51.100.1")
	for i := 0; i < 12; i++ {
		id := h.add(newID(t))
		if !served(t, addrs[0], id) {
			t.Fatalf("successful connection %d from one address was refused", i)
		}
	}
}

// charges counts the charges the listener has made, through its test
// hook, so a test probes only once the server's accounting is done.
func charges(t *testing.T) *atomic.Int64 {
	t.Helper()
	var n atomic.Int64
	set(t, &failCharged, func() { n.Add(1) })
	return &n
}

// closedAfter waits until the server has made want charges, then makes
// exactly one probe, and says whether the server closed it before any TLS
// work: a connection it serves waits for a hello and is still open when
// the read times out.
func closedAfter(t *testing.T, n *atomic.Int64, want int64, addr string) bool {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); n.Load() < want; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the server made %d charges, want %d", n.Load(), want)
		}
	}
	c, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return !open(c)
}

// Several sources fail enough handshakes to empty the global budget: a
// source never seen is then closed at once, a source a member's handshake
// completed from still connects, and the stranger connects again once
// one token has refilled.
//
// Requirements: N1; PROTOCOL 4.6
func TestAnEmptyGlobalFailureBudgetClosesUnfamiliarSourcesButNotKnownMembers(t *testing.T) {
	start := time.Now()
	var shift atomic.Int64
	set(t, &failClock, func() time.Time { return start.Add(time.Duration(shift.Load())) })
	set(t, &failBurst, 100.0)
	set(t, &failAllBurst, 3.0)
	set(t, &failAllPerSec, 1.0)
	n := charges(t)
	h := &memberH{}
	addrs := serveFrom(t, newID(t), h, "198.51.100.1", "198.51.100.2", "198.51.100.3", "198.51.100.4", "198.51.100.5")
	id := h.add(newID(t))
	warm(t, addrs[3], id)
	for _, a := range addrs[:3] {
		junk(t, a)
	}
	junk(t, addrs[3]) // a known source fails at zero: the balance is not overdrawn
	if !closedAfter(t, n, 4, addrs[4]) {
		t.Fatal("a source never seen was not closed with the global budget spent")
	}
	if !served(t, addrs[3], id) {
		t.Fatal("a source a member connected from was refused with the global budget spent")
	}
	shift.Add(int64(1100 * time.Millisecond)) // one token refilled, none owed
	if !served(t, addrs[4], id) {
		t.Fatal("the unfamiliar source was still refused after a token refilled")
	}
}

// Failures spend the budgets of an IPv6 /64, its /56 and its /48, the
// larger two at two and four times the burst. When the table is full a
// bucket holding debt is kept, so it cannot be refreshed by more
// failures, and a known member's own /64 is not held to the /56's budget
// that a neighbour spent.
//
// Requirements: N1; PROTOCOL 4.6
func TestAPartlySpentIPv6BucketSurvivesAFullTableAndKnownMembersSkipTheAggregates(t *testing.T) {
	start := time.Now()
	set(t, &failClock, func() time.Time { return start })
	set(t, &failBurst, 4.0)
	set(t, &maxFailSources, 3)
	set(t, &maxPerSource, 8)
	set(t, &maxPerSlash56, 16)
	set(t, &maxPerSlash48, 32)
	l := &limitListener{recent: node.NewRecent[time.Time](8)}
	conn := func(addr string) *limitConn { return &limitConn{srcs: sourceCounts(addr)} }
	known, neighbour, other := "[2001:db8:0:1::1]:1", "[2001:db8:0:2::1]:1", "[2001:db8:0:3::1]:1"
	for i := 0; i < 3; i++ {
		l.failed(conn(known))
	}
	l.failed(conn(neighbour)) // the table is full: eviction runs
	g56 := conn(known).srcs[1].key
	if b := l.failSrc[g56]; b == nil || b.tokens != 4 {
		t.Fatalf("the /56 bucket after four failures = %+v, want 4 of 8 tokens kept", b)
	}
	for i := 0; i < 4; i++ {
		l.failed(conn(neighbour))
	}
	if !l.throttled(conn(other).srcs) {
		t.Fatal("a source in a /56 whose budget a neighbour spent was not throttled")
	}
	*l.recent.Use(conn(known).srcs[0].key) = time.Now()
	if l.throttled(conn(known).srcs) {
		t.Fatal("a known member's /64 was held to its /56's spent budget")
	}
}

// A client that completes TLS but fails the session proof is charged: the
// next connection from its address is closed before any TLS work.
//
// Requirements: N1; PROTOCOL 4.6
func TestAFailedSessionProofIsChargedAndTheNextAttemptNeverReachesTLS(t *testing.T) {
	set(t, &failClock, time.Now)
	set(t, &failBurst, 1.0)
	n := charges(t)
	h := &memberH{}
	addrs := serveFrom(t, newID(t), h, "198.51.100.1")
	addr := addrs[0]
	cert, err := newID(t).linkCert()
	if err != nil {
		t.Fatal(err)
	}
	cfg := linkTLS()
	cfg.Certificates, cfg.InsecureSkipVerify = []tls.Certificate{cert}, true
	nc, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	tc := tls.Client(nc, cfg)
	if err := tc.Handshake(); err != nil {
		t.Fatalf("the TLS handshake itself failed: %v", err)
	}
	_, _ = tc.Write([]byte("not a session proof"))
	tc.Close()
	if !closedAfter(t, n, 1, addr) {
		t.Fatal("a source that failed its session proof was not closed before TLS on its next attempt")
	}
}

// A handshake that proves the key of a machine in no room here is charged
// like a failure, also when it completes: strangers cannot loop them.
//
// Requirements: N1; PROTOCOL 4.6
func TestStrangerHandshakesAreChargedToTheSourceBudget(t *testing.T) {
	set(t, &failClock, time.Now)
	set(t, &failBurst, 2.0)
	set(t, &failPerSec, 0.001)
	n := charges(t)
	h := &memberH{}
	addrs := serveFrom(t, newID(t), h, "198.51.100.1")
	for i := 0; i < 2; i++ {
		if c := holdTLS(t, addrs[0]); c == nil {
			t.Fatalf("stranger handshake %d within the budget failed", i)
		}
	}
	if !closedAfter(t, n, 2, addrs[0]) {
		t.Fatal("a source whose strangers' handshakes spent its budget was not closed before TLS")
	}
}
