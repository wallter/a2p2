package daemon

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/surfacetest"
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

func TestThePageListensOnlyOnALiteralLoopbackAddress(t *testing.T) {
	t.Parallel()
	for addr, ok := range map[string]bool{
		"127.0.0.1:7422": true, "[::1]:0": true, "127.0.0.1:0": true,
		"0.0.0.0:7422": false, "localhost:7422": false, "example.com:7422": false, "[::]:7422": false,
		"10.0.0.1:7422": false, "127.0.0.1": false, "": false,
	} {
		if err := CheckUIAddr(addr); (err == nil) != ok {
			t.Errorf("%q: %v", addr, err)
		}
	}

	addr := freePort(t)
	_, port, _ := net.SplitHostPort(addr)
	home, err := os.MkdirTemp(surfacetest.SockTemp(), "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	if err := SaveConfig(home, Config{Name: "solo", UI: "0.0.0.0:" + port}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err = RunWith(ctx, home, "test", RunOpts{})
	if err == nil || !strings.Contains(err.Error(), "loopback IP address") {
		t.Fatalf("ui on 0.0.0.0: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "a2p2.db")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the daemon got as far as its database: %v", err)
	}
}
