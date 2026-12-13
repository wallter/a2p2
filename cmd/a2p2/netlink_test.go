package main

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// Before the yes, net on with a proxy and the link states the facts: the
// proxy resolved from this terminal (host and port, that it has
// credentials, never them, and the NO_PROXY list), and that the network's
// operator can read room text over the link.
//
// Requirements: N1
func TestNetOnProxyAndLinkPromptStatesTheFacts(t *testing.T) {
	cliHome(t)
	t.Setenv("HTTPS_PROXY", "http://alice:pw0rd@proxy.example:3128")
	t.Setenv("NO_PROXY", ".corp.example,10.0.0.0/8")
	d := newDaemonForCLI(t)
	_, serr, err := d.run(t, true, "no\n", "net", "on", "--outbound-only", "--proxy", "env", "--link-only")
	if err == nil {
		t.Fatal("applied without a yes")
	}
	ask := strings.Index(serr, "Apply this?")
	for _, want := range []string{"Read from this terminal's HTTPS_PROXY and NO_PROXY", "proxy.example:3128",
		"with credentials, kept in proxy-credentials", ".corp.example,10.0.0.0/8", "nothing of what is said",
		"can read and keep: room text", node.LinkOnlyText, "network alert names it for 24 hours"} {
		if i := strings.Index(serr, want); i < 0 || i > ask {
			t.Errorf("not said before the question: %q\n%s", want, serr)
		}
	}
	if strings.Contains(serr, "pw0rd") || strings.Contains(serr, "alice") {
		t.Fatalf("credentials shown: %s", serr)
	}
}

// Each refusal of net on's proxy and link flags, before anything is asked:
// an https:// proxy, a SOCKS proxy, --proxy env with no HTTPS_PROXY, and a
// proxy or the link on a machine that listens.
//
// Requirements: N1
func TestNetOnRefusesHTTPSAndSOCKSProxiesAndListeningMachines(t *testing.T) {
	cliHome(t)
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("https_proxy", "")
	d := newDaemonForCLI(t)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"on", "--outbound-only", "--proxy", "https://u:secret@proxy.example:443"}, "TLS to the proxy is not supported"},
		{[]string{"on", "--outbound-only", "--proxy", "socks5://proxy.example:1080"}, "SOCKS proxies are not supported"},
		{[]string{"on", "--outbound-only", "--proxy", "env"}, "HTTPS_PROXY is not set"},
		{[]string{"on", "--outbound-only", "--proxy", "http://proxy.example:3128/path"}, "http://host:port"},
		{[]string{"on", "127.0.0.1:0", "--proxy", "http://proxy.example:3128"}, "connects out only"},
		{[]string{"on", "127.0.0.1:0", "--link"}, "connects out only"},
		{[]string{"off", "--link"}, "a2p2 net on"},
	} {
		_, serr, err := d.run(t, true, "yes\n", "net", c.args...)
		if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(serr, "Apply this?") || strings.Contains(err.Error(), "secret") {
			t.Errorf("net %v: %v; %q", c.args, err, serr)
		}
	}
	if st := d.s.Network(); st.State != node.NetworkOff {
		t.Fatalf("a decision was applied: %+v", st)
	}
}

// joinTr records what each join would dial, and fails.
type joinTr struct {
	mu     sync.Mutex
	addrs  [][]string
	server []string
}

func (j *joinTr) Join(ctx context.Context, addrs []string, _ func(string) error, _ []byte) (node.JoinReply, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.addrs = append(j.addrs, slices.Clone(addrs))
	j.server = append(j.server, node.JoinServerOf(ctx))
	return node.JoinReply{}, errors.New("unreachable")
}

func (j *joinTr) last() ([]string, string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.addrs) == 0 {
		return nil, ""
	}
	return j.addrs[len(j.addrs)-1], j.server[len(j.server)-1]
}

func linkToken(t *testing.T) (string, core.Token) {
	t.Helper()
	tok := core.Token{Addrs: []string{"192.0.2.10:7423"}, Links: []string{"https://link.example/a2p2"}}
	tok.Secret[0], tok.Fingerprint[0] = 1, 2
	s, err := core.EncodeToken(tok)
	if err != nil {
		t.Fatal(err)
	}
	return s, tok
}

// a2p2 join names an invite's link URL and asks before anything is
// dialled: with no, the join dials only the pinned addresses; with yes,
// the link URL too, with the admin machine's node id for its hello.
// Without a terminal, or without a link decision, nothing is asked and
// the link URL is not used.
//
// Requirements: N1, T2
func TestJoinPromptNamesLinkURLBeforeDial(t *testing.T) {
	cliHome(t)
	token, tok := linkToken(t)
	admin := hex.EncodeToString(tok.Fingerprint[:])
	tr := &joinTr{}
	rig := func(link bool) *daemonForCLI {
		return newDaemonForCLISurface(t, statusWith(localapi.Network{State: "outbound", Link: link}), localapi.Info{Version: "t"},
			func(r *node.Rooms, o *node.SurfaceOpts) {
				o.Network = node.Network{State: node.NetworkOutbound, Link: link}
				o.Joiner = node.NewJoiner(r, tr, node.JoinerOpts{Name: "m"})
			})
	}
	d := rig(true)
	_, serr, err := d.run(t, true, "no\n", "join", token)
	addrs, _ := tr.last()
	if err == nil || !strings.Contains(serr, "https://link.example/a2p2") || !strings.Contains(serr, "readable by the network's operator") ||
		!strings.Contains(serr, "Use these HTTPS addresses?") || !slices.Equal(addrs, tok.Addrs) {
		t.Fatalf("no: dialled %v; %v; %s", addrs, err, serr)
	}
	_, _, err = d.run(t, true, "yes\n", "join", token)
	addrs, server := tr.last()
	if err == nil || !slices.Equal(addrs, append(slices.Clone(tok.Addrs), tok.Links...)) || server != admin {
		t.Fatalf("yes: dialled %v as %q; %v", addrs, server, err)
	}
	n := len(tr.addrs)
	_, serr, _ = d.run(t, false, "yes\n", "join", token)
	if addrs, _ := tr.last(); len(tr.addrs) != n+1 || !slices.Equal(addrs, tok.Addrs) || strings.Contains(serr, "Use these HTTPS") {
		t.Fatalf("no terminal: dialled %v; %s", addrs, serr)
	}
	_, serr, _ = rig(false).run(t, true, "yes\nyes\n", "join", token)
	if addrs, _ := tr.last(); !slices.Equal(addrs, tok.Addrs) || !strings.Contains(serr, "does not include --link") ||
		strings.Contains(serr, "Use these HTTPS") {
		t.Fatalf("no link decision: dialled %v; %s", addrs, serr)
	}
}

// connectProxy answers every CONNECT 403 and records its targets.
type connectProxy struct {
	addr string
	mu   sync.Mutex
	seen []string
}

func newConnectProxy(t *testing.T) *connectProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	p := &connectProxy{addr: ln.Addr().String()}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				req, err := http.ReadRequest(bufio.NewReader(c))
				if err != nil {
					return
				}
				p.mu.Lock()
				p.seen = append(p.seen, req.Host)
				p.mu.Unlock()
				_, _ = c.Write([]byte("HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\n\r\n"))
			}()
		}
	}()
	return p
}

func (p *connectProxy) count(target string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, s := range p.seen {
		if s == target {
			n++
		}
	}
	return n
}

// net check --invite lists an invite's link URLs and contacts none; with
// --link it sends each one hello, through the decision's proxy as the
// daemon would.
//
// Requirements: N1
func TestNetCheckInviteLinkOnlyWithFlag(t *testing.T) {
	cliHome(t)
	px := newConnectProxy(t)
	token, _ := linkToken(t)
	d := newDaemonForCLIWith(t, statusWith(localapi.Network{State: "outbound", Proxy: "http://" + px.addr}))
	out, _, err := d.run(t, false, "", "net", "check", "--invite", token)
	if err != nil || !strings.Contains(out, "https://link.example/a2p2") || !strings.Contains(out, "not contacted") ||
		px.count("link.example:443") != 0 || px.count("192.0.2.10:7423") != 1 {
		t.Fatalf("without --link: %v; %v; %s", px.seen, err, out)
	}
	out, _, err = d.run(t, false, "", "net", "check", "--invite", "--link", token)
	if err != nil || px.count("link.example:443") != 1 || !strings.Contains(out, "HTTPS address: ") || strings.Contains(out, "not contacted") {
		t.Fatalf("with --link: %v; %v; %s", px.seen, err, out)
	}
	if _, _, err := d.run(t, false, "", "net", "check", "--link"); err == nil {
		t.Fatal("--link without --invite accepted")
	}
}

// status shows the proxy without credentials, whether the link is on,
// and per machine its transport and, on lines of their own, its last
// verified answer and current failure, its link URLs and those offered
// by a member, not dialled.
//
// Requirements: N1, N2
func TestStatusShowsTransportAndReachability(t *testing.T) {
	cliHome(t)
	peer := strings.Repeat("cd", 32)
	st := localapi.Status{Network: localapi.Network{State: "outbound", Proxy: "http://proxy.example:3128", ProxyAuth: true, Link: true},
		Peers: []localapi.Peer{{Node: peer, Name: "hosted", Links: []string{"https://hosted.example"},
			Offered: []string{"https://other.example/x"},
			Transport: &localapi.Transport{Transport: node.TransportFallback, FallbackSince: "2026-12-07T09:00:00.000Z",
				Verified: "2026-12-07T09:30:00.000Z", VerifiedVia: node.TransportFallback,
				Failure: "link https://hosted.example: status 503", FailedAt: "2026-12-07T09:40:00.000Z"}}}}
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v2/status" {
				_ = json.NewEncoder(w).Encode(st)
				return
			}
			h.ServeHTTP(w, r)
		})
	})
	out, _, err := d.run(t, false, "", "status")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"proxy http://proxy.example:3128 with credentials", "link on:", "transport link (fallback) since",
		"last verified answer", "over link (fallback); failing since", "status 503",
		"link URLs (given by a person): https://hosted.example",
		"link URL offered by a member, not dialled: https://other.example/x; add it to link_peers"} {
		if !strings.Contains(out, want) {
			t.Errorf("status lacks %q:\n%s", want, out)
		}
	}
	lines := strings.Split(out, "\n")
	ti, ri := -1, -1
	for i, l := range lines {
		if strings.Contains(l, "transport link (fallback)") {
			ti = i
		}
		if strings.Contains(l, "last verified answer") {
			ri = i
		}
	}
	if ti < 0 || ri < 0 || ti == ri {
		t.Fatalf("transport and reachability not apart:\n%s", out)
	}
}

// With no daemon running, net check HOST:PORT reads the saved decision
// and goes through its proxy rather than around it; a database that
// cannot be read stops it before anything is dialled.
//
// Requirements: N1
func TestNetCheckWithoutADaemonGoesThroughTheSavedProxy(t *testing.T) {
	cliHome(t)
	home := os.Getenv("A2P2_HOME")
	px := newConnectProxy(t)
	st, err := store.Open(filepath.Join(home, "a2p2.db"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := st.RecordDecision(context.Background(), store.Request{ID: "d1", Kind: store.RequestNetwork, Action: node.NetworkOutbound,
		Role: "proxy", Draft: `{"proxy":"http://` + px.addr + `"}`, Created: now, DecidedAt: now}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	// Nothing answers as an a2p2 machine at that address: the check says so
	// and fails (exit 1), but it went through the saved proxy.
	if _, err := cli(t, "net", "check", "192.0.2.10:7423"); err == nil || !strings.Contains(err.Error(), "did not answer as an a2p2 machine") {
		t.Fatal(err)
	}
	if px.count("192.0.2.10:7423") != 1 {
		t.Fatalf("not through the saved proxy: %v", px.seen)
	}
	if err := os.WriteFile(filepath.Join(home, "a2p2.db"), []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(home, "a2p2.db-wal"))
	if _, err := cli(t, "net", "check", "192.0.2.11:7423"); err == nil || !strings.Contains(err.Error(), "nothing was tried") {
		t.Fatalf("unreadable decision: %v", err)
	}
	if px.count("192.0.2.11:7423") != 0 {
		t.Fatal("dialled with the decision unread")
	}
}

// The closing advice of net check --invite says when the admin machine
// answered with the invite's key at its HTTPS address.
//
// Requirements: N1
func TestNetCheckInviteAdviceNamesAVerifiedLinkURL(t *testing.T) {
	if got := reachedLink([]linkCheck{{URL: "https://a.example", Tried: true}, {URL: "https://b.example", Tried: true, Reached: true}}); got != "https://b.example" {
		t.Fatalf("reached %q", got)
	}
	if got := reachedLink([]linkCheck{{URL: "https://a.example"}}); got != "" {
		t.Fatalf("reached %q", got)
	}
}
