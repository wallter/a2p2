package daemon

import (
	"crypto/tls"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
)

func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	return addr
}

func accepts(addr string) bool {
	c, err := net.DialTimeout("tcp4", addr, 500*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// certAt returns the certificate of what listens at addr, or empty. Once a
// daemon has left a port, another program on the computer can take it.
func certAt(addr string) string {
	c, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp4", addr, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		return ""
	}
	defer c.Close()
	return string(c.ConnectionState().PeerCertificates[0].Raw)
}

func TestANetworkingDecisionIsAppliedByTheDaemonItself(t *testing.T) {
	t.Parallel()
	m := newMachineOpts(t, "solo", nil, true)
	addr := freePort(t)
	pid := call[localapi.Status](m, "status", localapi.Empty{}).PID
	st := m.decide(localapi.NetReq{State: node.NetworkOn, Listen: addr})
	if st.Network.Applied != "" || len(st.Listen) != 1 || st.Listen[0] != addr {
		t.Fatalf("on: %+v %v", st.Network, st.Listen)
	}
	var own string
	surfacetest.Eventually(t, 60*time.Second, "the listener to answer", func() bool { own = certAt(addr); return own != "" })
	st = m.decide(localapi.NetReq{State: node.NetworkOff})
	if len(st.Listen) != 0 || st.PID != pid {
		t.Fatalf("off: listen %v pid %d (was %d)", st.Listen, st.PID, pid)
	}
	if certAt(addr) == own {
		t.Fatal("networking off, yet the daemon still accepts connections")
	}
	if m.done == nil {
		t.Fatal("the daemon stopped")
	}
}

func TestAnAddressThatCannotBeBoundLeavesAWorkingDaemonThatSaysSo(t *testing.T) {
	t.Parallel()
	m := newMachineOpts(t, "solo", nil, true)
	busy, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	st := m.decide(localapi.NetReq{State: node.NetworkOn, Listen: busy.Addr().String()})
	if st.Network.Applied != node.NetworkOutbound || !strings.HasPrefix(st.Network.Reason, "not listening: ") || len(st.Listen) != 0 {
		t.Fatalf("on, port taken: %+v %v", st.Network, st.Listen)
	}
	as := call[localapi.AlertsResp](m, "alerts", localapi.WaitReq{})
	if len(as.Alerts) != 1 || as.Alerts[0].Kind != node.AlertNetwork || !strings.Contains(as.Alerts[0].Text, "not listening") {
		t.Fatalf("alerts: %+v", as)
	}
	var page struct {
		Status localapi.Status `json:"status"`
	}
	if code := m.ui("GET", "/api/state", nil, &page); code != 200 || page.Status.Network.Reason != st.Network.Reason {
		t.Fatalf("page: %d %+v", code, page.Status.Network)
	}
	if st := m.decide(localapi.NetReq{State: node.NetworkOff}); st.Network.Applied != "" || st.Network.Reason != "" {
		t.Fatalf("off after a failed bind: %+v", st.Network)
	}
	addr := busy.Addr().String()
	busy.Close()
	if st := m.decide(localapi.NetReq{State: node.NetworkOn, Listen: addr}); st.Network.Applied != "" {
		t.Fatalf("on once the port is free: %+v", st.Network)
	}
	surfacetest.Eventually(t, 60*time.Second, "the listener to accept", func() bool { return accepts(addr) })

	m.stop()
	again, err := net.Listen("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	m.start()
	if st := call[localapi.Status](m, "status", localapi.Empty{}); st.Network.State != node.NetworkOn || st.Network.Applied != node.NetworkOutbound {
		t.Fatalf("started with the port taken: %+v", st.Network)
	}
}
