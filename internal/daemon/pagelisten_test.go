package daemon

import (
	"errors"
	"net"
	"slices"
	"testing"
)

type pageAt struct {
	net.Listener
	addr *net.TCPAddr
}

func (p pageAt) Addr() net.Addr { return p.addr }

func TestThePageComesBackOnThePortItHadLast(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	taken := map[string]bool{DefaultUI: true}
	var tried []string
	listen := func(addr string) (net.Listener, error) {
		tried = append(tried, addr)
		if taken[addr] {
			return nil, errors.New("taken")
		}
		a, err := net.ResolveTCPAddr("tcp", addr)
		if a.Port == 0 {
			a.Port = 50123
		}
		return pageAt{addr: a}, err
	}
	at := func(configured string) string {
		t.Helper()
		tried = nil
		ln, fault := listenPage(home, configured, listen)
		if ln == nil {
			t.Fatal(fault)
		}
		return ln.Addr().String()
	}
	if got := at(""); got != "127.0.0.1:50123" {
		t.Fatalf("the usual port is taken: %s", got)
	}
	taken = map[string]bool{} // free again: the open tab is at the other one
	if got := at(""); got != "127.0.0.1:50123" || len(tried) != 1 {
		t.Fatalf("after a restart: %s, tried %v", got, tried)
	}
	if got := at("127.0.0.1:6000"); got != "127.0.0.1:6000" {
		t.Fatalf("a configured address comes first: %s", got)
	}
	taken["127.0.0.1:6000"] = true // what is remembered is taken: the usual one follows
	if got := at(""); got != DefaultUI || !slices.Equal(tried, []string{"127.0.0.1:6000", DefaultUI}) {
		t.Fatalf("the remembered port is taken: %s, tried %v", got, tried)
	}
}
