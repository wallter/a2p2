package peer

import (
	"net"
	"sync/atomic"
	"testing"
	"time"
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
