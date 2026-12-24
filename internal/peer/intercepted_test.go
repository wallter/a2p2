package peer

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"errors"
	"math/big"
	"net"
	"net/netip"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/wire"
)

type inspector struct {
	addr string
	node string
}

func startInspector(t *testing.T, issuer string, chain bool) inspector {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: issuer},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, caKey.Public(), caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := hex.EncodeToString(pub)
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: id},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, ca, pub, caKey)
	if err != nil {
		t.Fatal(err)
	}
	cert := tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: key}
	if chain {
		cert.Certificate = append(cert.Certificate, caDER)
	}
	return inspector{addr: serveProbeCert(t, cert), node: id}
}

func serveProbeCert(t *testing.T, cert tls.Certificate) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				c.SetDeadline(time.Now().Add(5 * time.Second))
				_ = tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}).Handshake()
			}()
		}
	}()
	return ln.Addr().String()
}

func TestAnEd25519CertificateIsRefusedWhateverItNames(t *testing.T) {
	t.Parallel()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := hex.EncodeToString(pub)
	cert := certFor(t, pub, key, id)
	der := cert.Certificate[0]
	if _, err := ownCert(cert.Certificate); err == nil {
		t.Fatal("accepted an Ed25519 certificate")
	}
	addr := serveProbeCert(t, cert)
	p := NewProber(newID(t))
	for _, got := range []wire.AddrCheck{p.ProbeWith(bg, addr, nil), p.Probe(bg, id, addr)} {
		if got.Result != wire.ProbeIntercepted || got.Node != "" {
			t.Errorf("probe of an Ed25519 certificate: %+v", got)
		}
	}
	in := startInspector(t, "Example CA", false)
	if got := p.Probe(bg, in.node, in.addr); got.Result != wire.ProbeIntercepted {
		t.Errorf("CA-issued leaf: %+v", got)
	}
	bad := append([]byte(nil), der...)
	bad[len(bad)-1] ^= 1
	for name, raw := range map[string][][]byte{
		"wrong CN":      certFor(t, pub, key, newID(t).NodeID()).Certificate,
		"chain":         {der, der},
		"bad signature": {bad},
	} {
		if _, err := certNode(raw); !errors.As(err, new(*Intercepted)) {
			t.Errorf("%s: want Intercepted, got %v", name, err)
		}
	}
}

func TestProbeOfAnInspectedConnectionIsInterceptedWithItsIssuer(t *testing.T) {
	t.Parallel()
	p := NewProber(newID(t))
	for _, c := range []struct {
		name  string
		chain bool
	}{{"a two-certificate chain", true}, {"a single CA-issued leaf", false}} {
		t.Run(c.name, func(t *testing.T) {
			in := startInspector(t, "Example Corp Inspection CA", c.chain)
			got := p.Probe(bg, in.node, in.addr)
			if got.Result != wire.ProbeIntercepted || got.Issuer != "Example Corp Inspection CA" ||
				got.Detail != `the certificate there claims the issuer "Example Corp Inspection CA"; it is not the other machine's own` {
				t.Fatalf("%+v", got)
			}
			if got := p.ProbeWith(bg, in.addr, nil); got.Result != wire.ProbeIntercepted {
				t.Fatalf("any key: %+v", got)
			}
		})
	}
}

func TestAnInterceptedIssuerNameIsBoundedAndOnlyPlainCharactersSurvive(t *testing.T) {
	t.Parallel()
	in := startInspector(t, "Evil\" \u2028\u2029\u202e\n\x1b[2J CA (R&D) "+strings.Repeat("x", 300), true)
	got := NewProber(newID(t)).Probe(bg, in.node, in.addr)
	if got.Result != wire.ProbeIntercepted {
		t.Fatalf("%+v", got)
	}
	for _, s := range []string{got.Issuer, got.Detail, (&Intercepted{Issuer: got.Issuer}).Error()} {
		if strings.ContainsAny(s[strings.Index(s, "Evil"):], "\x1b\u202e\u2028\u2029\n") || len(s) > 500 {
			t.Fatalf("not safe to show: %q", s)
		}
	}
	if strings.ContainsRune(got.Issuer, '"') || !strings.HasPrefix(got.Issuer, "Evil? ????") ||
		!strings.Contains(got.Issuer, "CA (R&D) ") || !strings.HasSuffix(got.Issuer, "...") {
		t.Fatalf("%q", got.Issuer)
	}
}

func TestAJoinThroughAnInspectingProxySaysSo(t *testing.T) {
	t.Parallel()
	in := startInspector(t, "Example Corp Inspection CA", true)
	_, err := NewJoinClient(newID(t)).Join(bg, []string{in.addr}, func(string) error { return nil }, []byte("{}"))
	var ic *Intercepted
	if !errors.As(err, &ic) || ic.Issuer != "Example Corp Inspection CA" ||
		!strings.Contains(err.Error(), "claims the issuer") || !strings.Contains(err.Error(), "is one possible cause") || strings.Contains(err.Error(), "exactly one") {
		t.Fatalf("%v", err)
	}
}

func TestProbeKeepsItsOtherAnswersNextToIntercepted(t *testing.T) {
	a := newPM(t, "a", true)
	p := NewProber(newID(t))
	plain := silent(t)
	if got := p.Probe(bg, a.node(), a.addr); got.Result != wire.ProbeReached {
		t.Fatalf("a2p2 machine: %+v", got)
	}
	if got := p.Probe(bg, newID(t).NodeID(), a.addr); got.Result != wire.ProbeWrongKey {
		t.Fatalf("wrong key: %+v", got)
	}
	defer func(d time.Duration) { probeTLSTimeout = d }(probeTLSTimeout)
	probeTLSTimeout = time.Second
	if got := p.Probe(bg, a.node(), plain); got.Result != wire.ProbeTimeout {
		t.Fatalf("plain TCP that never answers: %+v", got)
	}

	if err := certNodeOfWebServer(t); err == nil || errors.As(err, new(*Intercepted)) {
		t.Fatalf("a certificate naming no key: %v", err)
	}
}

func certNodeOfWebServer(t *testing.T) error {
	t.Helper()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caT := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Public CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	caDER, err := x509.CreateCertificate(rand.Reader, caT, caT, caKey.Public(), caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := x509.ParseCertificate(caDER)
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	lt := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "www.example.org"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, lt, ca, pub, caKey)
	if err != nil {
		t.Fatal(err)
	}
	_, err = certNode([][]byte{der, caDER})
	return err
}

func TestNoRouteToAnAttachedSubnetIsAVPNOrFirewallBlock(t *testing.T) {
	t.Parallel()
	nets := []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24"), netip.MustParsePrefix("fe80::/64"),
		netip.MustParsePrefix("0.0.0.0/0")}
	dial := func(ip string, err error) error {
		return &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.ParseIP(ip), Port: 7423}, Err: err}
	}
	fast, slow := time.Millisecond, 3*time.Second
	for _, c := range []struct {
		name string
		err  error
		host string
		took time.Duration
		want bool
	}{
		{"no route on the attached subnet, at once", dial("192.168.1.241", syscall.EHOSTUNREACH), "192.168.1.241", fast, true},
		{"no route on the attached subnet, after seconds (a neighbour that does not answer)", dial("192.168.1.241", syscall.EHOSTUNREACH), "192.168.1.241", slow, false},
		{"no route at a link-local address (zone unknown)", dial("fe80::1", syscall.EHOSTUNREACH), "fe80::1", fast, false},
		{"no route at an IPv4 link-local address", dial("169.254.1.2", syscall.EHOSTUNREACH), "169.254.1.2", fast, false},
		{"no route elsewhere, with a /0 in the list", dial("203.0.113.9", syscall.EHOSTUNREACH), "203.0.113.9", fast, false},
		{"network unreachable on the subnet", dial("192.168.1.241", syscall.ENETUNREACH), "192.168.1.241", fast, false},
		{"refused on the subnet", dial("192.168.1.241", syscall.ECONNREFUSED), "192.168.1.241", fast, false},
		{"no route, host name resolved to the subnet", dial("192.168.1.7", syscall.EHOSTUNREACH), "printer.local", fast, true},
		{"no route, no address known", errors.New("connect: no route to host"), "printer.local", fast, false},
	} {
		if got := noRouteOnLink(c.err, c.host, nets, c.took); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	if noRouteOnLink(dial("192.168.1.241", syscall.EHOSTUNREACH), "192.168.1.241", nil, fast) {
		t.Error("no attached subnet is known")
	}
}

func TestAnInterfaceAddressWithoutAPlainMaskIsNotAnAttachedSubnet(t *testing.T) {
	t.Parallel()
	ip4 := net.ParseIP("192.168.1.10")
	for _, c := range []struct {
		name string
		a    net.Addr
		want string
	}{
		{"a /24", &net.IPNet{IP: ip4, Mask: net.CIDRMask(24, 32)}, "192.168.1.0/24"},
		{"a /24 in a 16-byte mask", &net.IPNet{IP: ip4.To16(), Mask: net.CIDRMask(120, 128)}, "192.168.1.0/24"},
		{"no mask", &net.IPNet{IP: ip4}, ""},
		{"a mask that is not a prefix", &net.IPNet{IP: ip4, Mask: net.IPMask{255, 0, 255, 0}}, ""},
		{"a /0", &net.IPNet{IP: ip4, Mask: net.CIDRMask(0, 32)}, ""},
		{"an IPv6 link-local /64", &net.IPNet{IP: net.ParseIP("fe80::1"), Mask: net.CIDRMask(64, 128)}, ""},
		{"an IPv4 link-local /16", &net.IPNet{IP: net.ParseIP("169.254.3.4"), Mask: net.CIDRMask(16, 32)}, ""},
		{"not a network address", &net.IPAddr{IP: ip4}, ""},
	} {
		got, ok := attachedPrefix(c.a)
		if (c.want == "") == ok || ok && got.String() != c.want {
			t.Errorf("%s: %v %v, want %q", c.name, got, ok, c.want)
		}
	}
}

func TestWhatIsAcceptedDidNotChangeAndOnlyAReSignedLeafIsCalledIntercepted(t *testing.T) {
	t.Parallel()
	machine := newID(t)
	id := machine.NodeID()
	pub := machine.Key.MLDSA().Public()
	mk := func(cn, issuer string, leafPub any, signer any) []byte {
		t.Helper()
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: cn},
			NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
		parent := tmpl
		if issuer != "" {
			parent = &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: issuer},
				NotBefore: tmpl.NotBefore, NotAfter: tmpl.NotAfter, IsCA: true, BasicConstraintsValid: true}
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, leafPub, signer)
		if err != nil {
			t.Fatal(err)
		}
		return der
	}
	proxyKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	other := newID(t).Key.MLDSA()
	otherPub, otherKey := other.Public(), other
	own := mustCert(t, machine).Certificate[0]

	if got, err := certNode([][]byte{own}); err != nil || got != id {
		t.Fatalf("a machine's own certificate: %q, %v", got, err)
	}
	var icpt *Intercepted
	for name, certs := range map[string][][]byte{
		"a leaf with the proxy's own key, issued by its CA": {mk(id, "Inspection CA", &proxyKey.PublicKey, proxyKey)},
		"the machine's key, signed by a CA":                 {mk(id, "Inspection CA", pub, proxyKey)},
		"the machine's certificate with a second one":       {own, own},
	} {
		if _, err := certNode(certs); !errors.As(err, &icpt) {
			t.Errorf("%s: want Intercepted, got %v", name, err)
		}
	}
	for name, certs := range map[string][][]byte{
		"one self-signed certificate that names another machine's key": {mk(id, "", otherPub, otherKey)},
		"a server that names no machine key":                           {mk("example.com", "Some CA", &proxyKey.PublicKey, proxyKey)},
		"no certificate":                                               {},
	} {
		if _, err := certNode(certs); err == nil || errors.As(err, &icpt) {
			t.Errorf("%s: want a plain refusal, got %v", name, err)
		}
	}
}
