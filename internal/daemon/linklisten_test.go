package daemon

import (
	"bufio"
	"bytes"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// linkHello sends a hello to the link listener at addr for nodeID and
// returns the answer's AUTH, or an error if nothing answered.
func linkHello(t *testing.T, addr, nodeID string) (core.ILinkResponseAuth, error) {
	t.Helper()
	a := core.ILinkRequestAuth{Route: core.ILinkHello, Aud: nodeID, Nonce: strings.Repeat("ab", 16), Time: core.ILinkTime(time.Now())}
	enc, err := a.Encode()
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := core.WriteILinkEnvelope(&buf, enc, nil, []byte(core.ILinkHelloRequestBody), nil); err != nil {
		t.Fatal(err)
	}
	c := &http.Client{Timeout: 5 * time.Second}
	resp, err := c.Post("http://"+addr+"/l/v3/hello", "application/json", &buf)
	if err != nil {
		return core.ILinkResponseAuth{}, err
	}
	defer resp.Body.Close()
	hd, err := core.ReadILinkHead(bufio.NewReader(resp.Body))
	if err != nil {
		t.Fatalf("hello answer %d not signed: %v", resp.StatusCode, err)
	}
	ra, err := core.ParseILinkResponseAuth(hd.Auth)
	if err != nil {
		t.Fatal(err)
	}
	k, err := core.ParseILinkKey(ra.Key)
	if err != nil || !core.VerifyILinkResponse(k, hd.Auth, hd.Sig) || !ra.Answers(enc) {
		t.Fatalf("hello answer does not verify: %v", err)
	}
	return ra, nil
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

// config.json link_listen serves the inspectable link only while
// networking is on, signed with this machine's key; it stops with
// networking off. A link_listen that is not loopback is not served
// without link_listen_public, and status warns either way.
//
// Requirements: N1; PROTOCOL 11.2
func TestLinkListenServesOnlyWhileNetworkingIsOnAndNeedsConsentOffLoopback(t *testing.T) {
	addr := freeAddr(t)
	m := newMachineWith(t, "a", func(home string) {
		if err := SaveConfig(home, Config{Name: "a", UI: "127.0.0.1:0", LinkListen: addr}); err != nil {
			t.Fatal(err)
		}
	})
	if _, err := linkHello(t, addr, m.node); err == nil {
		t.Fatal("the link listener runs with networking off")
	}
	m.decide(localapi.NetReq{State: node.NetworkOn, Listen: m.ln.ln.Addr().String()})
	var ra core.ILinkResponseAuth
	eventually(t, "the link listener", func() bool {
		var err error
		ra, err = linkHello(t, addr, m.node)
		return err == nil
	})
	if ra.Node != m.node || ra.Status != 200 || len(ra.Run) != 32 {
		t.Fatalf("hello: %+v", ra)
	}
	if w := LinkListenWarnings(m.home); len(w) != 0 {
		t.Fatalf("loopback warned: %v", w)
	}
	m.decide(localapi.NetReq{State: node.NetworkOff})
	eventually(t, "the link listener to stop", func() bool {
		_, err := linkHello(t, addr, m.node)
		return err != nil
	})

	for _, c := range []struct {
		listen string
		public bool
		ok     bool
		warn   string
	}{
		{"127.0.0.1:8080", false, true, ""},
		{"[::1]:8080", false, true, ""},
		{"localhost:8080", false, true, ""},
		{"0.0.0.0:8080", false, false, "is not served"},
		{"192.0.2.7:8080", false, false, "is not served"},
		{"0.0.0.0:8080", true, true, "plain HTTP"},
		{"8080", true, false, "not host:port"},
	} {
		if err := checkLinkListen(c.listen, c.public); (err == nil) != c.ok {
			t.Errorf("%s public %v: %v", c.listen, c.public, err)
		}
		home := t.TempDir()
		_ = SaveConfig(home, Config{LinkListen: c.listen, LinkListenPublic: c.public})
		w := LinkListenWarnings(home)
		if c.warn == "" && len(w) != 0 || c.warn != "" && (len(w) != 1 || !strings.Contains(w[0], c.warn)) {
			t.Errorf("%s public %v: warnings %v", c.listen, c.public, w)
		}
	}
}

// The daemon does not serve link_listen off loopback without
// link_listen_public, nor with networking outbound; with networking on it
// serves hello, and a stopped daemon leaves nothing listening.
//
// Requirements: N1; PROTOCOL 11.2
func TestLinkListenRefusedOffLoopbackAndWhenOutboundAndStopsWithTheDaemon(t *testing.T) {
	addr := freeAddr(t)
	_, port, _ := net.SplitHostPort(addr)
	m := newMachineWith(t, "a", func(home string) {
		if err := SaveConfig(home, Config{Name: "a", UI: "127.0.0.1:0", LinkListen: "0.0.0.0:" + port}); err != nil {
			t.Fatal(err)
		}
	})
	m.decide(localapi.NetReq{State: node.NetworkOn, Listen: m.ln.ln.Addr().String()})
	if _, err := linkHello(t, addr, m.node); err == nil {
		t.Fatal("served off loopback without link_listen_public")
	}

	addr = freeAddr(t)
	m2 := newMachineWith(t, "b", func(home string) {
		if err := SaveConfig(home, Config{Name: "b", UI: "127.0.0.1:0", LinkListen: addr}); err != nil {
			t.Fatal(err)
		}
	})
	m2.decide(localapi.NetReq{State: node.NetworkOutbound})
	if _, err := linkHello(t, addr, m2.node); err == nil {
		t.Fatal("served with networking outbound")
	}
	m2.decide(localapi.NetReq{State: node.NetworkOn, Listen: m2.ln.ln.Addr().String()})
	eventually(t, "the link listener", func() bool {
		_, err := linkHello(t, addr, m2.node)
		return err == nil
	})
	m2.stop()
	if c, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		c.Close()
		t.Fatal("still listening after the daemon stopped")
	}
}
