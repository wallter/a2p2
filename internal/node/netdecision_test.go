package node

import (
	"context"
	"encoding/json"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// networkAlerts are the network alerts that are not about a listener.
func networkAlerts(t *testing.T, s *Surface) []Alert {
	t.Helper()
	as, err := s.Alerts(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []Alert
	for _, a := range as {
		if a.Kind == AlertNetwork {
			out = append(out, a)
		}
	}
	return out
}

// A decision that adds, changes or drops a proxy or the link is a network
// alert for 24 hours, naming the decision and what it changed; one that
// changes neither raises none.
//
// Requirements: N1
func TestProxyOrLinkDecisionRaisesAlert(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	e := &surfEnv{t: t, path: t.TempDir() + "/a2p2.db", key: newSurf(t).key, now: func() time.Time { return now }}
	e.open()
	e.s.saveCreds = func(string, string) error { return nil }
	if as := networkAlerts(t, e.s); len(as) != 0 {
		t.Fatalf("alerts before any decision: %+v", as)
	}
	if _, err := e.s.SetNetwork(ctx, Network{State: NetworkOutbound}, ""); err != nil {
		t.Fatal(err)
	}
	if as := networkAlerts(t, e.s); len(as) != 0 {
		t.Fatalf("alert for a decision without a proxy or the link: %+v", as)
	}
	n, err := e.s.SetNetwork(ctx, Network{State: NetworkOutbound, Proxy: "http://proxy.example:3128", NoProxy: "10.0.0.0/8"}, "u:p")
	if err != nil {
		t.Fatal(err)
	}
	as := networkAlerts(t, e.s)
	if len(as) != 1 || as[0].ID != n.Request || !strings.Contains(as[0].Text, "networking decision "+n.Request) ||
		!strings.Contains(as[0].Text, "http://proxy.example:3128") || !strings.Contains(as[0].Text, "10.0.0.0/8") ||
		strings.Contains(as[0].Text, "u:p") || !as[0].Since.Equal(n.At) {
		t.Fatalf("proxy alert %+v", as)
	}
	now = now.Add(time.Hour)
	n, err = e.s.SetNetwork(ctx, Network{State: NetworkOutbound, Proxy: "http://proxy.example:3128", NoProxy: "10.0.0.0/8", Link: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	as = networkAlerts(t, e.s)
	if len(as) != 1 || as[0].ID != n.Request || !strings.Contains(as[0].Text, "HTTPS addresses") ||
		!strings.Contains(as[0].Text, "network operator can read") || strings.Contains(as[0].Text, "proxy") {
		t.Fatalf("link alert %+v", as)
	}
	// The same settings decided again do not end the alert early.
	now = now.Add(5 * time.Minute)
	if _, err := e.s.SetNetwork(ctx, Network{State: NetworkOutbound, Proxy: "http://proxy.example:3128", NoProxy: "10.0.0.0/8", Link: true}, ""); err != nil {
		t.Fatal(err)
	}
	if as := networkAlerts(t, e.s); len(as) != 1 || as[0].ID != n.Request {
		t.Fatalf("a repeated decision changed the alert: %+v", as)
	}
	now = now.Add(DecisionAlertFor - 6*time.Minute)
	if as := networkAlerts(t, e.s); len(as) != 1 {
		t.Fatalf("alert gone before 24 hours: %+v", as)
	}
	now = now.Add(time.Minute)
	if as := networkAlerts(t, e.s); len(as) != 0 {
		t.Fatalf("alert after 24 hours: %+v", as)
	}
	// Dropping both is a change too.
	if _, err := e.s.SetNetwork(ctx, Network{State: NetworkOff}, ""); err != nil {
		t.Fatal(err)
	}
	as = networkAlerts(t, e.s)
	if len(as) != 1 || !strings.Contains(as[0].Text, "no longer used") {
		t.Fatalf("drop alert %+v", as)
	}
}

// The proxy's credentials go to the credentials hook alone: the recorded
// decision (role, draft, text), the requests list and what LoadNetwork
// reads hold none, and a decision without a proxy removes them.
//
// Requirements: N1
func TestProxyCredentialsNeverInDecision(t *testing.T) {
	ctx := context.Background()
	e := newSurf(t)
	var kept []string
	e.s.saveCreds = func(id, c string) error {
		if c != "" && id == "" {
			t.Error("credentials kept without their decision's id")
		}
		kept = append(kept, c)
		return nil
	}
	const secret = "alice:s3cr%40t"
	n, err := e.s.SetNetwork(ctx, Network{State: NetworkOutbound, Proxy: "http://proxy.example:3128", Link: true, LinkOnly: true}, secret)
	if err != nil {
		t.Fatal(err)
	}
	if len(kept) != 1 || kept[0] != secret {
		t.Fatalf("credentials kept %q", kept)
	}
	qs, err := e.st.Requests(ctx, "", store.RequestApproved)
	if err != nil || len(qs) != 1 {
		t.Fatalf("requests %+v %v", qs, err)
	}
	b, _ := json.Marshal(qs)
	v, err := e.s.Describe(ctx, qs[0])
	if err != nil {
		t.Fatal(err)
	}
	vb, _ := json.Marshal(v)
	loaded, err := LoadNetwork(ctx, e.st)
	if err != nil {
		t.Fatal(err)
	}
	lb, _ := json.Marshal(loaded)
	st, err := e.s.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sb, _ := json.Marshal(st.Decided)
	for what, s := range map[string]string{"request row": string(b), "request text": string(vb), "decision": string(lb), "status": string(sb)} {
		if strings.Contains(s, "s3cr") || strings.Contains(s, "alice") {
			t.Fatalf("%s holds the credentials: %s", what, s)
		}
	}
	if loaded.Proxy != "http://proxy.example:3128" || !loaded.Link || !loaded.LinkOnly || loaded.Request != n.Request ||
		!strings.Contains(v.Text, "http://proxy.example:3128") || !strings.Contains(v.Text, "readable by the network's operator") {
		t.Fatalf("decision %+v, text %q", loaded, v.Text)
	}
	if _, err := e.s.SetNetwork(ctx, Network{State: NetworkOutbound}, ""); err != nil {
		t.Fatal(err)
	}
	if len(kept) != 2 || kept[1] != "" {
		t.Fatalf("credentials not removed with the proxy: %q", kept)
	}
}

// Each refusal of a networking decision with a proxy or the link: an
// https:// or SOCKS proxy, credentials in the proxy URL, a proxy or the
// link on a machine that listens, NO_PROXY or credentials without a
// proxy, and credentials with nowhere to keep them. Nothing is recorded.
//
// Requirements: N1
func TestNetworkDecisionRefusesProxiesAndLinksItCannotHonour(t *testing.T) {
	ctx := context.Background()
	e := newSurf(t)
	cases := []struct {
		name  string
		n     Network
		creds string
		word  string
	}{
		{"https proxy", Network{State: NetworkOutbound, Proxy: "https://proxy.example:443"}, "", "TLS to the proxy is not supported"},
		{"socks proxy", Network{State: NetworkOutbound, Proxy: "socks5://proxy.example:1080"}, "", "SOCKS"},
		{"credentials in the URL", Network{State: NetworkOutbound, Proxy: "http://u:p@proxy.example:3128"}, "", "apart"},
		{"proxy path", Network{State: NetworkOutbound, Proxy: "http://proxy.example:3128/x"}, "", "http://host:port"},
		{"proxy while listening", Network{State: NetworkOn, Listen: "0.0.0.0:7423", Proxy: "http://proxy.example:3128"}, "", "connects out only"},
		{"link while listening", Network{State: NetworkOn, Listen: "0.0.0.0:7423", Link: true}, "", "connects out only"},
		{"no_proxy alone", Network{State: NetworkOutbound, NoProxy: "10.0.0.0/8"}, "", "need a proxy"},
		{"credentials alone", Network{State: NetworkOutbound}, "u:p", "need a proxy"},
		{"credentials kept nowhere", Network{State: NetworkOutbound, Proxy: "http://proxy.example:3128"}, "u:p", "cannot keep"},
	}
	for _, c := range cases {
		_, err := e.s.SetNetwork(ctx, c.n, c.creds)
		if !isUser(err) || !strings.Contains(err.Error(), c.word) || strings.Contains(err.Error(), "u:p") {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	if qs, err := e.st.Requests(ctx, "", store.RequestApproved); err != nil || len(qs) != 0 {
		t.Fatalf("recorded %+v %v", qs, err)
	}
}

// Under a proxy, a name another machine gave is skipped at the dial: it
// counts neither as a failure nor as an address still working, so a peer
// whose other addresses all failed is in fallback; a name a person gave
// still counts. Without the proxy the name counts again.
//
// Requirements: N1, N2
func TestPinnedFailingIgnoresNamesSkippedUnderAProxy(t *testing.T) {
	b := NewAddrBook()
	peer := strings.Repeat("ab", 32)
	now := time.Now()
	b.Heard(peer, []string{"203.0.113.5:7423", "member.example:7423"}, now)
	b.Failed(peer, "203.0.113.5:7423", now)
	if _, failing := b.PinnedFailing(peer); failing {
		t.Fatal("failing while a name is untried, without a proxy")
	}
	b.SetProxied(func(string) bool { return true })
	since, failing := b.PinnedFailing(peer)
	if !failing || since.IsZero() {
		t.Fatal("a name skipped under the proxy keeps the peer from fallback")
	}
	held := b.Held(peer)
	if len(held) != 1 || held[0].Addr != "member.example:7423" || held[0].Why != ProxySkipText {
		t.Fatalf("held %+v", held)
	}
	// Only the skipped name: nothing is dialled, nothing is failing.
	b2 := NewAddrBook()
	b2.SetProxied(func(string) bool { return true })
	b2.Heard(peer, []string{"member.example:7423"}, now)
	if _, failing := b2.PinnedFailing(peer); failing {
		t.Fatal("failing with no address dialled")
	}
	// A name a person gave is dialled through the proxy and counts.
	b.Learn(peer, []string{"member.example:7423"}, now)
	if _, failing := b.PinnedFailing(peer); failing {
		t.Fatal("a given name that never failed does not count")
	}
}

// net check probes members' pinned addresses only where the pulls would
// dial them: not under --link-only for a member with a link URL a person
// gave, and not a name another machine gave that the proxy would have to
// look up. Each is listed as not tried, with why.
//
// Requirements: N1, N2
func TestNetCheckProbesNoPinnedAddressUnderLinkOnlyOrASkippedName(t *testing.T) {
	a, b, _, _, _ := dialBackRoom(t)
	for _, c := range []struct {
		name string
		net  Network
		prep func(*AddrBook)
		addr string
		why  string
	}{
		{"link only", Network{State: NetworkOutbound, Link: true, LinkOnly: true}, func(bk *AddrBook) {
			bk.Learn(b.id, []string{"192.0.2.5:7423"}, *a.clock)
			bk.SetLinkPeers(map[string]string{b.id: "https://hub.example"})
		}, "192.0.2.5:7423", LinkOnlyDetail},
		{"proxy", Network{State: NetworkOutbound, Proxy: "http://proxy.example:3128"}, func(bk *AddrBook) {
			bk.Listed(b.id, []string{"hub.example:7423"}, *a.clock)
			bk.SetProxied(func(string) bool { return true })
		}, "hub.example:7423", ProxySkipText},
	} {
		book := NewAddrBook()
		c.prep(book)
		s, err := OpenSurface(context.Background(), a.m, a.r, SurfaceOpts{Name: "a", Book: book, Probe: answerProber{}, Network: c.net,
			Resolve: func(context.Context, string) ([]netip.Addr, error) {
				t.Errorf("%s: a name was looked up", c.name)
				return nil, nil
			}})
		if err != nil {
			t.Fatal(err)
		}
		nc, err := s.NetCheck(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, m := range nc.Members {
			for _, ac := range m.Addrs {
				if ac.Addr == c.addr {
					found = true
					if ac.Result != ProbeNotTried || ac.Detail != c.why {
						t.Errorf("%s: %+v", c.name, ac)
					}
				}
			}
		}
		if !found {
			t.Errorf("%s: %s not listed: %+v", c.name, c.addr, nc.Members)
		}
	}
}
