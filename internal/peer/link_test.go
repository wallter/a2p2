package peer

import (
	"bytes"
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"errors"
	"math/big"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// mustCert is id's own machine certificate.
func mustCert(t *testing.T, id *Identity) tls.Certificate {
	t.Helper()
	c, err := selfSigned(id)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// certParts are the parts of a machine certificate a test may change
// before it is made (forgedCert).
type certParts struct {
	tmpl    *x509.Certificate
	tlsKey  *mldsa.PrivateKey // signs the certificate and the handshake
	bind    binding           // the binding extension's value
	extras  []pkix.Extension  // replaces the binding extension when set
	noBind  bool              // no binding extension at all
	carried *core.PublicKey   // when set, the binding names this key
}

// forgedCert is id's machine certificate as selfSigned makes it, with
// change applied to its parts first.
func forgedCert(t *testing.T, id *Identity, change func(*certParts)) tls.Certificate {
	t.Helper()
	tlsKey, err := mldsa.GenerateKey(mldsa.MLDSA87())
	if err != nil {
		t.Fatal(err)
	}
	p := &certParts{tlsKey: tlsKey, tmpl: &x509.Certificate{SerialNumber: big.NewInt(1),
		Subject: pkix.Name{CommonName: id.NodeID()}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}}
	sign := func() {
		sig, err := id.Key.Sign(bindingDomain, p.tlsKey.PublicKey().Bytes())
		if err != nil {
			t.Fatal(err)
		}
		p.bind = binding{Key: id.Key.Public().Bytes(), Sig: sig}
	}
	sign()
	if change != nil {
		change(p)
	}
	if p.carried != nil {
		p.bind.Key = p.carried.Bytes()
	}
	ext, err := asn1.Marshal(p.bind)
	if err != nil {
		t.Fatal(err)
	}
	switch {
	case p.extras != nil:
		p.tmpl.ExtraExtensions = p.extras
	case !p.noBind:
		p.tmpl.ExtraExtensions = []pkix.Extension{{Id: bindingOID, Value: ext}}
	}
	der, err := x509.CreateCertificate(rand.Reader, p.tmpl, p.tmpl, p.tlsKey.PublicKey(), p.tlsKey)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: p.tlsKey}
}

// componentCert is the certificate of the first draft of wire v3: the
// identity's own ML-DSA-87 half as the TLS key, with a binding the
// identity really signed (both halves), so that the only thing wrong with
// it is the reuse of the component.
func componentCert(t *testing.T, id *Identity) tls.Certificate {
	t.Helper()
	ml := id.Key.MLDSA()
	return forgedCert(t, id, func(p *certParts) {
		p.tlsKey = ml
		sig, err := id.Key.Sign(bindingDomain, ml.PublicKey().Bytes())
		if err != nil {
			t.Fatal(err)
		}
		p.bind.Sig = sig
	})
}

func hexOf(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, 2*len(b))
	for i, x := range b {
		out[2*i], out[2*i+1] = digits[x>>4], digits[x&15]
	}
	return string(out)
}

// handshake dials addr with cfg and returns the finished state.
func handshake(t *testing.T, addr string, cfg *tls.Config) (tls.ConnectionState, error) {
	t.Helper()
	raw, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	_ = raw.SetDeadline(time.Now().Add(5 * time.Second))
	c := tls.Client(raw, cfg)
	if err := c.Handshake(); err != nil {
		return tls.ConnectionState{}, err
	}
	// A TLS 1.3 server reports a refused client certificate only on the
	// first read.
	_, _ = c.Write([]byte("GET / HTTP/1.1\r\nHost: x\r\n\r\n"))
	if _, err := c.Read(make([]byte, 1)); err != nil && !errors.Is(err, os.ErrDeadlineExceeded) &&
		(strings.Contains(err.Error(), "certificate") || strings.Contains(err.Error(), "handshake")) {
		return tls.ConnectionState{}, err
	}
	return c.ConnectionState(), nil
}

// A real a2p2 handshake negotiates exactly TLS 1.3, AES-256-GCM and
// SecP384r1MLKEM1024, and proves the server's composite key. If a Go
// release stops honouring the cipher-suite override this fails loudly:
// the link would otherwise quietly use AES-128-GCM.
// Requirements: D75 (CNSA 2.0 suite on the peer link)
func TestTheLinkNegotiatesAES256AndTheHybridKEM(t *testing.T) {
	if len(defaultCipherSuitesTLS13) != 1 || defaultCipherSuitesTLS13[0] != tls.TLS_AES_256_GCM_SHA384 ||
		len(defaultCipherSuitesTLS13NoAES) != 1 || defaultCipherSuitesTLS13NoAES[0] != tls.TLS_AES_256_GCM_SHA384 {
		t.Fatalf("crypto/tls defaults not overridden: %v %v", defaultCipherSuitesTLS13, defaultCipherSuitesTLS13NoAES)
	}
	srv := newID(t)
	addr := serve(t, srv, &countH{}, nil)
	cli := newID(t)
	var proven string
	cfg := clientTLS(mustCert(t, cli), func(raw [][]byte) error {
		n, err := certNode(raw)
		proven = n
		return err
	})
	cs, err := handshake(t, addr, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if cs.Version != tls.VersionTLS13 || cs.CipherSuite != tls.TLS_AES_256_GCM_SHA384 || cs.CurveID != tls.SecP384r1MLKEM1024 {
		t.Fatalf("negotiated version %x, %s, %s; want TLS 1.3, TLS_AES_256_GCM_SHA384, SecP384r1MLKEM1024",
			cs.Version, tls.CipherSuiteName(cs.CipherSuite), cs.CurveID)
	}
	if proven != srv.NodeID() || !PeerKey(cs).Equal(srv.Key.Public()) {
		t.Fatal("the server's composite key was not proven")
	}
	// A client with Go's defaults (every suite and group it offers) still
	// gets only AES-256-GCM and the hybrid group from an a2p2 server.
	plain := &tls.Config{InsecureSkipVerify: true, Certificates: []tls.Certificate{mustCert(t, newID(t))}}
	cs, err = handshake(t, addr, plain)
	if err != nil {
		t.Fatal(err)
	}
	if cs.CipherSuite != tls.TLS_AES_256_GCM_SHA384 || cs.CurveID != tls.SecP384r1MLKEM1024 {
		t.Fatalf("a default client got %s and %s", tls.CipherSuiteName(cs.CipherSuite), cs.CurveID)
	}
	// checkLink refuses anything else, whichever side negotiated it.
	for name, bad := range map[string]tls.ConnectionState{
		"AES-128-GCM": {Version: tls.VersionTLS13, CipherSuite: tls.TLS_AES_128_GCM_SHA256, CurveID: tls.SecP384r1MLKEM1024},
		"ChaCha20":    {Version: tls.VersionTLS13, CipherSuite: tls.TLS_CHACHA20_POLY1305_SHA256, CurveID: tls.SecP384r1MLKEM1024},
		"X25519":      {Version: tls.VersionTLS13, CipherSuite: tls.TLS_AES_256_GCM_SHA384, CurveID: tls.X25519},
		"TLS 1.2":     {Version: tls.VersionTLS12, CipherSuite: tls.TLS_AES_256_GCM_SHA384, CurveID: tls.SecP384r1MLKEM1024},
	} {
		if checkLink(bad) == nil {
			t.Errorf("checkLink accepted %s", name)
		}
	}
}

// Both ends offer and accept SecP384r1MLKEM1024 only: a peer that offers
// only a classical or another hybrid group gets no handshake, as client or
// as server.
// Requirements: D75 (owner decision 2)
func TestAPeerOfferingOnlyX25519IsRefused(t *testing.T) {
	addr := serve(t, newID(t), &countH{}, nil)
	for _, groups := range [][]tls.CurveID{{tls.X25519}, {tls.X25519MLKEM768}, {tls.CurveP384}, {tls.SecP256r1MLKEM768}} {
		cfg := &tls.Config{InsecureSkipVerify: true, Certificates: []tls.Certificate{mustCert(t, newID(t))},
			CurvePreferences: groups, MinVersion: tls.VersionTLS13}
		if _, err := handshake(t, addr, cfg); err == nil {
			t.Errorf("a client offering only %v was served", groups)
		}
	}
	// A server that offers only X25519 is refused by an a2p2 client.
	srvID := newID(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	scfg := &tls.Config{Certificates: []tls.Certificate{mustCert(t, srvID)}, CurvePreferences: []tls.CurveID{tls.X25519},
		ClientAuth: tls.RequireAnyClientCert}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); _ = tls.Server(c, scfg).Handshake() }()
		}
	}()
	cfg := clientTLS(mustCert(t, newID(t)), func(raw [][]byte) error { _, err := certNode(raw); return err })
	if _, err := handshake(t, ln.Addr().String(), cfg); err == nil {
		t.Fatal("an a2p2 client completed a handshake with an X25519-only server")
	}
}

// An Ed25519 certificate (the identity of wire version 2) is refused, as
// a client's and as a server's, and so is any certificate whose two keys
// are not those of its CN.
// Requirements: D75 (owner decision 3), T7
func TestAnEd25519PeerCertificateIsRefused(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	edCert := certFor(t, pub, priv, hexOf(pub))
	if _, err := certNode(edCert.Certificate); err == nil {
		t.Fatal("certNode accepted an Ed25519 certificate")
	}
	// As a client.
	h := &countH{}
	addr := serve(t, newID(t), h, nil)
	c := rawClient(edCert)
	if code, err := post(c, addr, pathPullV3, string(mustBody(t, opening()))); err == nil {
		t.Fatalf("an Ed25519 client was served: %d", code)
	}
	if h.calls.Load() != 0 {
		t.Fatal("an Ed25519 client reached the handler")
	}
	// As a server.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	scfg := &tls.Config{Certificates: []tls.Certificate{edCert}, ClientAuth: tls.RequireAnyClientCert}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); _ = tls.Server(c, scfg).Handshake() }()
		}
	}()
	cfg := clientTLS(mustCert(t, newID(t)), func(raw [][]byte) error { _, err := certNode(raw); return err })
	if _, err := handshake(t, ln.Addr().String(), cfg); err == nil {
		t.Fatal("an a2p2 client accepted an Ed25519 server")
	}
	// Forms of a machine certificate that are not one.
	id, other := newID(t), newID(t)
	bindOf := func(p *certParts) []byte { b, _ := asn1.Marshal(p.bind); return b }
	for name, cert := range map[string]tls.Certificate{
		"CN of another node": forgedCert(t, id, func(p *certParts) { p.tmpl.Subject.CommonName = other.NodeID() }),
		"no binding":         forgedCert(t, id, func(p *certParts) { p.noBind = true }),
		"two bindings": forgedCert(t, id, func(p *certParts) {
			p.extras = []pkix.Extension{{Id: bindingOID, Value: bindOf(p)}, {Id: append(asn1.ObjectIdentifier{}, bindingOID...), Value: bindOf(p)}}
		}),
		"a binding naming another key": forgedCert(t, id, func(p *certParts) { p.carried = other.Key.Public() }),
		"a binding of another TLS key": forgedCert(t, id, func(p *certParts) {
			k, _ := mldsa.GenerateKey(mldsa.MLDSA87())
			p.tlsKey = k
		}),
		"a binding signed by another identity": forgedCert(t, id, func(p *certParts) {
			p.bind.Sig, _ = other.Key.Sign(bindingDomain, p.tlsKey.PublicKey().Bytes())
		}),
		"a binding under another domain": forgedCert(t, id, func(p *certParts) {
			p.bind.Sig, _ = id.Key.Sign(sessionDomain, p.tlsKey.PublicKey().Bytes())
		}),
		"a binding with a short signature": forgedCert(t, id, func(p *certParts) { p.bind.Sig = p.bind.Sig[:100] }),
		"a URI besides": forgedCert(t, id, func(p *certParts) {
			u, _ := url.Parse("a2p2:p384:" + hexOf(id.Key.Public().P384Bytes()))
			p.tmpl.URIs = []*url.URL{u}
		}),
		"the identity's ML-DSA half as the TLS key": componentCert(t, id),
	} {
		if _, err := certNode(cert.Certificate); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if got, err := certNode(mustCert(t, id).Certificate); err != nil || got != id.NodeID() {
		t.Fatalf("own certificate: %s %v", got, err)
	}
}

// The certificate's TLS key is a key of its own, not a component of the
// identity (RFC 10073 section 9.3): fresh per process, shared by the
// process's clients and listener, and bound to the identity by the
// identity's composite signature, which certKey checks. The node id the
// binding names is the hash of both halves of the identity.
// Requirements: T2, D75
func TestTheTLSKeyIsNotAComponentOfTheIdentity(t *testing.T) {
	id := newID(t)
	cert, err := id.linkCert()
	if err != nil {
		t.Fatal(err)
	}
	c, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	tlsPub := c.PublicKey.(*mldsa.PublicKey).Bytes()
	if bytes.Equal(tlsPub, id.Key.Public().MLDSABytes()) {
		t.Fatal("the TLS key is the identity's ML-DSA-87 half")
	}
	if again, _ := id.linkCert(); !bytes.Equal(again.Certificate[0], cert.Certificate[0]) {
		t.Fatal("a second use made another certificate in the same process")
	}
	if other := mustCert(t, id); bytes.Equal(other.Certificate[0], cert.Certificate[0]) {
		t.Fatal("selfSigned reused a TLS key")
	}
	k, err := certKey(c, true)
	if err != nil || !k.Equal(id.Key.Public()) || k.NodeID() != id.NodeID() {
		t.Fatalf("certKey: %v", err)
	}
	if want, _ := core.NodeIDOf(id.Key.Public().MLDSABytes(), id.Key.Public().P384Bytes()); want != id.NodeID() {
		t.Fatal("node id is not the hash of both halves")
	}
}

// A home made by a2p2 0.4 or earlier is refused with a message saying
// what to do, and nothing in it is changed or deleted.
// Requirements: D75 (default 8)
func TestAHomeFromVersion04IsRefusedWithAClearMessage(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "identity.key")
	old := []byte(strings.Repeat("ab", 32) + "\n") // an Ed25519 seed in hex, as 0.4 wrote it
	if err := os.WriteFile(path, old, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := LoadIdentity(dir)
	if !errors.Is(err, ErrOldHome) {
		t.Fatalf("got %v, want ErrOldHome", err)
	}
	for _, want := range []string{"0.4 or earlier", "move the home aside", "nothing in it was changed"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message lacks %q: %s", want, err)
		}
	}
	if b, _ := os.ReadFile(path); !bytes.Equal(b, old) {
		t.Fatal("the old key file was changed")
	}
	// A database without a key is not given a new key either.
	dir2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir2, "a2p2.db"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadIdentity(dir2); !errors.Is(err, ErrOldHome) {
		t.Fatalf("database without key: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir2, "identity.key")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a key was made beside an old database")
	}
}

// The key file is version 3's: a header line and the 80-byte private key
// in hex, mode 0600, and it loads to the same node id.
func TestTheIdentityFileHoldsBothHalvesPrivately(t *testing.T) {
	dir := t.TempDir()
	a, err := LoadIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "identity.key"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 || lines[0] != identityHeader || len(lines[1]) != 2*core.PrivateKeySize {
		t.Fatalf("file form: %d lines", len(lines))
	}
	if c, err := LoadIdentity(dir); err != nil || c.NodeID() != a.NodeID() {
		t.Fatalf("reload: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "identity.key"), []byte(identityHeader+"\nzz\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadIdentity(dir); err == nil || errors.Is(err, ErrOldHome) {
		t.Fatalf("a damaged key: %v", err)
	}
}

// The server's choice of suite does not depend on the client sharing this
// process's override: a client built apart (testdata/suiteclient, no
// internal/peer in it) offering Go's own list, AES-128-GCM first, still
// gets TLS_AES_256_GCM_SHA384 and the hybrid group from an a2p2 server,
// and one that offers no AES-256 suite gets no handshake.
// Requirements: D75 (default 5)
func TestTheServerChoosesAES256ForAnIndependentClient(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a helper program")
	}
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go tool on PATH to build the helper")
	}
	bin := filepath.Join(t.TempDir(), "suiteclient")
	build := exec.Command(goTool, "build", "-o", bin, "./testdata/suiteclient")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the helper: %v\n%s", err, out)
	}
	addr := serve(t, newID(t), &countH{}, nil)
	run := func(mode string) (string, error) {
		cmd := exec.Command(bin, addr, mode)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		t.Logf("%s: %s %s", mode, strings.TrimSpace(stderr.String()), strings.TrimSpace(string(out)))
		return strings.TrimSpace(string(out)), err
	}
	got, err := run("default")
	if err != nil || got != "TLS_AES_256_GCM_SHA384 SecP384r1MLKEM1024" {
		t.Fatalf("a client offering Go's defaults got %q (%v)", got, err)
	}
	if got, err := run("no-aes256"); err == nil || !strings.HasPrefix(got, "error:") {
		t.Fatalf("a client offering no AES-256 suite got %q", got)
	}
}

// A certificate whose TLS key is the identity's own ML-DSA-87 half is
// refused even with a binding its owner validly signed: the component is
// never used alone (RFC 10073 section 9.3). The same certificate with a
// separate TLS key is accepted, so the reuse alone is what is refused.
// Requirements: T2, D75
func TestACertificateReusingTheIdentitysMLDSAHalfIsRefused(t *testing.T) {
	id := newID(t)
	reuse := componentCert(t, id)
	c, err := x509.ParseCertificate(reuse.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	var b binding
	for _, e := range c.Extensions {
		if e.Id.Equal(bindingOID) {
			_, _ = asn1.Unmarshal(e.Value, &b)
		}
	}
	if !id.Key.Public().Verify(bindingDomain, c.PublicKey.(*mldsa.PublicKey).Bytes(), b.Sig) {
		t.Fatal("the fixture's binding does not verify: it would not isolate the reuse")
	}
	if _, err := certNode(reuse.Certificate); err == nil || !strings.Contains(err.Error(), "component") {
		t.Fatalf("reuse of the ML-DSA half: %v", err)
	}
	if got, err := certNode(forgedCert(t, id, nil).Certificate); err != nil || got != id.NodeID() {
		t.Fatalf("the same certificate with a TLS key of its own: %q %v", got, err)
	}
}
