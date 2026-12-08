package daemon

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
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
	if b, _ := os.ReadFile(path); strings.TrimSpace(string(b)) != "alice:"+secret {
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
