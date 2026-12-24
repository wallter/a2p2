package peer

import (
	"bufio"
	"context"
	"crypto"
	"crypto/tls"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

type noKey struct{ pub crypto.PublicKey }

func (k noKey) Public() crypto.PublicKey { return k.pub }
func (noKey) Sign(io.Reader, []byte, crypto.SignerOpts) ([]byte, error) {
	return make([]byte, core.MLDSASignatureSize), nil
}

type cutConn struct {
	net.Conn
	writes int
	buf    []byte
	cut    bool
}

func (c *cutConn) Write(p []byte) (int, error) {
	if c.writes++; c.writes == 1 {
		return c.Conn.Write(p)
	}
	if c.cut {
		return len(p), nil
	}
	c.buf = append(c.buf, p...)
	for len(c.buf) >= 5 && !c.cut {
		n := 5 + int(binary.BigEndian.Uint16(c.buf[3:5]))
		if len(c.buf) < n {
			break
		}
		if _, err := c.Conn.Write(c.buf[:n]); err != nil {
			return 0, err
		}
		c.cut = c.buf[0] == 23
		c.buf = c.buf[n:]
	}
	return len(p), nil
}

func TestACopiedMemberCertificateWithoutItsKeyTakesNoMemberSlot(t *testing.T) {
	set(t, &maxPerSource, 3)
	set(t, &handshakeTimeout, 10*time.Second)
	h := &memberH{}
	addr := serveFrom(t, newID(t), h, "198.51.100.7")[0]
	victim := h.add(newID(t))
	cert, err := selfSigned(victim)
	if err != nil {
		t.Fatal(err)
	}
	copied := tls.Certificate{Certificate: cert.Certificate, PrivateKey: noKey{victim.Key.MLDSA().Public()}}
	var raw []net.Conn
	for i := 0; i < 4*maxPerSource; i++ {
		d, err := net.DialTimeout("tcp", addr, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		tc := tls.Client(&cutConn{Conn: d}, &tls.Config{MinVersion: tls.VersionTLS13,
			Certificates: []tls.Certificate{copied}, InsecureSkipVerify: true})
		_ = tc.SetDeadline(time.Now().Add(time.Second))
		_ = tc.Handshake()
		raw = append(raw, d)
	}
	if n := kept(raw); n != maxPerSource {
		t.Fatalf("%d connections that never proved the key were kept, the source's share is %d", n, maxPerSource)
	}
}

func TestAHandshakeFloodFromManySourcesDoesNotKeepOutAKnownMember(t *testing.T) {
	set(t, &maxPendingConns, 8)
	set(t, &maxKnownPending, 2)
	set(t, &maxPerSource, 8)
	set(t, &handshakeTimeout, 10*time.Second)
	h := &memberH{}
	addrs := serveFrom(t, newID(t), h, "198.51.100.1", "198.51.100.2", "198.51.100.3", "198.51.100.4", "203.0.113.5")
	id := h.add(newID(t))
	body := string(mustBody(t, opening()))
	first := keyClient(t, id)
	if code, err := post(first, addrs[4], pathPullV3, body); err != nil || code != http.StatusOK {
		t.Fatalf("before the flood: %d %v", code, err)
	}
	first.CloseIdleConnections()
	var held []net.Conn
	for _, a := range addrs[:4] {
		held = append(held, holdMany(t, a, maxPerSource, false)...)
	}
	if n := kept(held); n != maxPendingConns {
		t.Fatalf("the flood holds %d handshake slots, the test needs all %d", n, maxPendingConns)
	}
	for i := 0; i < 3; i++ {
		c := keyClient(t, id)
		c.Timeout = time.Second
		if code, err := post(c, addrs[4], pathPullV3, body); err != nil || code != http.StatusOK {
			t.Fatalf("a known member's new connection %d was not served during the flood: %d %v", i, code, err)
		}
		c.CloseIdleConnections()
	}
}

func TestOneIPv6Slash56OrSlash48HoldsNoMoreThanItsShare(t *testing.T) {
	set(t, &maxPerSource, 2)
	set(t, &maxPerSlash56, 3)
	set(t, &maxPerSlash48, 5)
	for _, tc := range []struct {
		name   string
		labels []string
		share  *int
	}{
		{"/56", []string{"2001:db8:0:1::1", "2001:db8:0:2::1", "2001:db8:0:3::1"}, &maxPerSlash56},
		{"/48", []string{"2001:db8:0:100::1", "2001:db8:0:200::1", "2001:db8:0:300::1", "2001:db8:0:400::1"}, &maxPerSlash48},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var held []net.Conn
			for _, a := range serveFrom(t, newID(t), &memberH{}, tc.labels...) {
				held = append(held, holdMany(t, a, maxPerSource, false)...)
			}
			if n := kept(held); n != *tc.share {
				t.Fatalf("one %s holds %d connections, its share is %d", tc.name, n, *tc.share)
			}
		})
	}
}

func holdKey(t *testing.T, addr string, id *Identity) net.Conn {
	t.Helper()
	cert, err := id.linkCert()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	cfg := linkTLS()
	cfg.Certificates, cfg.InsecureSkipVerify, cfg.NextProtos = []tls.Certificate{cert}, true, []string{"http/1.1"}
	c := tls.Client(raw, cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := dialLink(ctx, c, id); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestOneMemberKeyHoldsAtMostItsShareOfMemberSlots(t *testing.T) {
	set(t, &maxConns, 8)
	set(t, &maxPerKey, 3)
	h := &memberH{}
	addr := serveFrom(t, newID(t), h, "198.51.100.7")[0]
	hostile := h.add(newID(t))
	var held []net.Conn
	for i := 0; i < maxConns; i++ {
		held = append(held, holdKey(t, addr, hostile))
	}
	if n := kept(held); n != maxPerKey {
		t.Fatalf("one key holds %d member connections, its share is %d", n, maxPerKey)
	}
	c := keyClient(t, h.add(newID(t)))
	c.Timeout = time.Second
	if code, err := post(c, addr, pathPullV3, string(mustBody(t, opening()))); err != nil || code != http.StatusOK {
		t.Fatalf("another member was not served: %d %v", code, err)
	}
}

func do(t *testing.T, c net.Conn, br *bufio.Reader, body string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, "https://peer"+pathPullV3, strings.NewReader(body))
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	if err := req.Write(c); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	_ = c.SetDeadline(time.Time{})
	return resp
}

func TestMembershipIsCheckedAgainForEveryRequestOnAConnection(t *testing.T) {
	set(t, &strangerLife, 300*time.Millisecond)
	h := &memberH{}
	addr := serveFrom(t, newID(t), h, "198.51.100.7")[0]
	body := string(mustBody(t, opening()))

	joiner := newID(t)
	c := holdKey(t, addr, joiner)
	time.Sleep(100 * time.Millisecond)
	h.add(joiner)
	br := bufio.NewReader(c)
	if r := do(t, c, br, body); r.StatusCode != http.StatusOK || r.Close {
		t.Fatalf("a key that became a member: %d, close %v", r.StatusCode, r.Close)
	}
	time.Sleep(2 * strangerLife)
	if r := do(t, c, br, body); r.StatusCode != http.StatusOK {
		t.Fatalf("after a stranger's life: %d", r.StatusCode)
	}

	removed := h.add(newID(t))
	c = holdKey(t, addr, removed)
	br = bufio.NewReader(c)
	if r := do(t, c, br, body); r.StatusCode != http.StatusOK || r.Close {
		t.Fatalf("a member: %d, close %v", r.StatusCode, r.Close)
	}
	h.members.Delete(removed.NodeID())
	if r := do(t, c, br, body); !r.Close {
		t.Fatal("a removed key's connection was kept as a member's")
	}
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := br.ReadByte(); err == nil {
		t.Fatal("a removed key's connection was not closed")
	}
}

type memberFileH struct {
	*memberH
	*slowServe
}

func TestFileRateTableFullOfStrangersStillServesMembers(t *testing.T) {
	set(t, &rateMaxKeys, 4)
	set(t, &ratePerSec, 1e-6)
	m := &memberH{}
	h := memberFileH{m, &slowServe{size: 1, closed: make(chan struct{}),
		limits: wire.RateLimits{Total: time.Minute, Window: time.Second, MinRate: 1, Now: time.Now}}}
	addr := serveFrom(t, newID(t), h, "198.51.100.7")[0]
	url := "https://" + addr + filePathOf("r_"+strings.Repeat("0", 32), strings.Repeat("1", 64), strings.Repeat("e", 96))
	get := func(c *http.Client) int {
		resp, err := c.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode
	}
	refused := 0
	for i := 0; i < 3*rateMaxKeys; i++ {
		if get(keyClient(t, newID(t))) == http.StatusTooManyRequests {
			refused++
		}
	}
	if refused == 0 {
		t.Fatal("the strangers' file table never filled")
	}
	if code := get(keyClient(t, m.add(newID(t)))); code != http.StatusOK {
		t.Fatalf("a member's file request was refused while strangers filled their table: %d", code)
	}
}
