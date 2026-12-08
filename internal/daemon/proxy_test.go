package daemon

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// A decision's proxy credentials are kept in proxy-credentials, mode
// 0600, and nowhere else the daemon writes or shows: not the decision,
// status, the requests list, the database or the log. A decision without
// the proxy removes the file.
//
// Requirements: N1
func TestProxyCredentialsFileIsPrivateAndNeverShown(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a daemon")
	}
	m := newMachineWith(t, "alpha", nil)
	const secret = "s3cr3t-pw"
	st := m.decide(localapi.NetReq{State: node.NetworkOutbound, Proxy: "http://127.0.0.1:9", ProxyCredentials: "alice:" + secret, Link: true})
	if st.Network.Proxy != "http://127.0.0.1:9" || !st.Network.ProxyAuth || !st.Network.Link {
		t.Fatalf("status network %+v", st.Network)
	}
	path := filepath.Join(m.home, proxyCredsFile)
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("credentials file: %v %v", fi, err)
	}
	if b, _ := os.ReadFile(path); string(b) != st.Network.Request+"\nalice:"+secret+"\n" {
		t.Fatalf("credentials file holds %q", b)
	}
	sb, _ := json.Marshal(st)
	qs := call[localapi.RequestsResp](m, "requests", localapi.Empty{})
	qb, _ := json.Marshal(qs)
	al := call[localapi.AlertsResp](m, "alerts", localapi.WaitReq{})
	ab, _ := json.Marshal(al)
	if !strings.Contains(string(ab), "http://127.0.0.1:9") {
		t.Fatalf("no decision alert: %s", ab)
	}
	for what, s := range map[string]string{"status": string(sb), "requests": string(qb), "alerts": string(ab)} {
		if strings.Contains(s, secret) {
			t.Fatalf("%s shows the credentials: %s", what, s)
		}
	}
	m.stop() // the database and the log are complete once it stops
	entries, _ := os.ReadDir(m.home)
	for _, e := range entries {
		if e.IsDir() || e.Name() == proxyCredsFile || e.Name() == "sock" {
			continue
		}
		b, err := os.ReadFile(filepath.Join(m.home, e.Name()))
		if err == nil && strings.Contains(string(b), secret) {
			t.Fatalf("%s holds the credentials", e.Name())
		}
	}
	m.start()
	if st := m.decide(localapi.NetReq{State: node.NetworkOutbound}); st.Network.Proxy != "" || st.Network.ProxyAuth {
		t.Fatalf("after dropping the proxy: %+v", st.Network)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("credentials file kept: %v", err)
	}
}

// A daemon started with HTTPS_PROXY, HTTP_PROXY and ALL_PROXY set in its
// environment dials directly: the proxy sees no connection while two
// daemons join and exchange a message.
//
// Requirements: N1
func TestDaemonEnvironmentProxyIgnored(t *testing.T) {
	if testing.Short() {
		t.Skip("starts daemons")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var hits atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			hits.Add(1)
			c.Close()
		}
	}()
	proxy := "http://" + ln.Addr().String()
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy"} {
		t.Setenv(k, proxy)
	}
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
	a, b := newMachine(t, "alpha"), newMachine(t, "beta")
	room := call[localapi.Room](a, "room/create", localapi.RoomReq{Room: "team"}).ID
	join(t, a, b, room, localapi.InviteReq{}, false)
	ann, bea := a.agent("ann"), b.agent("bea")
	msg := call[localapi.SendResp](a, "send", localapi.SendReq{Agent: ann, Room: room, Text: "direct", To: []string{bea}})
	if es := inboxWait(b, bea); len(es) != 1 || es[0].ID != msg.ID {
		t.Fatalf("inbox %+v", es)
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the environment's proxy got %d connections", n)
	}
}

// forwardProxy carries CONNECT tunnels to their targets and records them.
type forwardProxy struct {
	addr string
	mu   sync.Mutex
	seen []string
	auth []string
}

func newForwardProxy(t *testing.T) *forwardProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	p := &forwardProxy{addr: ln.Addr().String()}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go p.serve(c)
		}
	}()
	return p
}

func (p *forwardProxy) serve(c net.Conn) {
	defer c.Close()
	br := bufio.NewReader(c)
	req, err := http.ReadRequest(br)
	if err != nil || req.Method != http.MethodConnect {
		return
	}
	p.mu.Lock()
	p.seen = append(p.seen, req.Host)
	p.auth = append(p.auth, req.Header.Get("Proxy-Authorization"))
	p.mu.Unlock()
	d, err := net.Dial("tcp", req.Host)
	if err != nil {
		_, _ = c.Write([]byte("HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n"))
		return
	}
	defer d.Close()
	_, _ = c.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n"))
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(d, br); done <- struct{}{} }()
	go func() { _, _ = io.Copy(c, d); done <- struct{}{} }()
	<-done
}

func (p *forwardProxy) tunnels(target string) (n int, auth []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, s := range p.seen {
		if s == target {
			n++
			auth = append(auth, p.auth[i])
		}
	}
	return n, auth
}

// A machine whose decision names a proxy joins and pulls through it, with
// the credentials from proxy-credentials: the daemon gives the person's
// proxy to the join and pull transports.
//
// Requirements: N1
func TestDaemonJoinsAndPullsThroughTheDecisionsProxy(t *testing.T) {
	if testing.Short() {
		t.Skip("starts daemons")
	}
	px := newForwardProxy(t)
	a := newMachine(t, "alpha")
	b := newMachineWith(t, "beta", nil)
	b.decide(localapi.NetReq{State: node.NetworkOutbound, Proxy: "http://" + px.addr, ProxyCredentials: "bob:pw"})
	room := call[localapi.Room](a, "room/create", localapi.RoomReq{Room: "team"}).ID
	join(t, a, b, room, localapi.InviteReq{}, false)
	ann, bea := a.agent("ann"), b.agent("bea")
	msg := call[localapi.SendResp](a, "send", localapi.SendReq{Agent: ann, Room: room, Text: "via the proxy", To: []string{bea}})
	if es := inboxWait(b, bea); len(es) != 1 || es[0].ID != msg.ID {
		t.Fatalf("inbox %+v", es)
	}
	n, auth := px.tunnels(a.ln.ln.Addr().String())
	if n < 2 {
		t.Fatalf("%d tunnels to the admin through the proxy; want the join and a pull", n)
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("bob:pw"))
	for _, h := range auth {
		if h != want {
			t.Fatalf("Proxy-Authorization %q", h)
		}
	}
}

// Credentials written for one decision are never used with another: a
// decision recorded after them (or one that failed to record) finds none.
//
// Requirements: N1
func TestProxyCredentialsOfAnotherDecisionAreNotUsed(t *testing.T) {
	home := t.TempDir()
	if err := writeProxyCredentials(home, "decision-b", "bob:pw"); err != nil {
		t.Fatal(err)
	}
	if c, err := readProxyCredentials(home, "decision-a"); err != nil || c != "" {
		t.Fatalf("another decision's credentials: %q %v", c, err)
	}
	if c, err := readProxyCredentials(home, "decision-b"); err != nil || c != "bob:pw" {
		t.Fatalf("its own credentials: %q %v", c, err)
	}
	p, err := proxyDialer(node.Network{State: node.NetworkOutbound, Proxy: "http://proxy.example:3128", Request: "decision-a"}, "")
	if err != nil || p == nil || p.String() != "http://proxy.example:3128" {
		t.Fatalf("dialer %v %v", p, err)
	}
}
