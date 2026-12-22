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

func mustCert(t *testing.T, id *Identity) tls.Certificate {
	t.Helper()
	c, err := selfSigned(id)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

type certParts struct {
	tmpl    *x509.Certificate
	tlsKey  *mldsa.PrivateKey
	bind    binding
	extras  []pkix.Extension
	noBind  bool
	carried *core.PublicKey
}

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

	_, _ = c.Write([]byte("GET / HTTP/1.1\r\nHost: x\r\n\r\n"))
	if _, err := c.Read(make([]byte, 1)); err != nil && !errors.Is(err, os.ErrDeadlineExceeded) &&
		(strings.Contains(err.Error(), "certificate") || strings.Contains(err.Error(), "handshake")) {
		return tls.ConnectionState{}, err
	}
	return c.ConnectionState(), nil
}

func TestTheLinkNegotiatesAES256AndTheHybridKEM(t *testing.T) {
	t.Parallel()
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

	plain := &tls.Config{InsecureSkipVerify: true, Certificates: []tls.Certificate{mustCert(t, newID(t))}}
	cs, err = handshake(t, addr, plain)
	if err != nil {
		t.Fatal(err)
	}
	if cs.CipherSuite != tls.TLS_AES_256_GCM_SHA384 || cs.CurveID != tls.SecP384r1MLKEM1024 {
		t.Fatalf("a default client got %s and %s", tls.CipherSuiteName(cs.CipherSuite), cs.CurveID)
	}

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

func TestAPeerOfferingOnlyX25519IsRefused(t *testing.T) {
	t.Parallel()
	addr := serve(t, newID(t), &countH{}, nil)
	for _, groups := range [][]tls.CurveID{{tls.X25519}, {tls.X25519MLKEM768}, {tls.CurveP384}, {tls.SecP256r1MLKEM768}} {
		cfg := &tls.Config{InsecureSkipVerify: true, Certificates: []tls.Certificate{mustCert(t, newID(t))},
			CurvePreferences: groups, MinVersion: tls.VersionTLS13}
		if _, err := handshake(t, addr, cfg); err == nil {
			t.Errorf("a client offering only %v was served", groups)
		}
	}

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

func TestAnEd25519PeerCertificateIsRefused(t *testing.T) {
	t.Parallel()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	edCert := certFor(t, pub, priv, hexOf(pub))
	if _, err := certNode(edCert.Certificate); err == nil {
		t.Fatal("certNode accepted an Ed25519 certificate")
	}

	h := &countH{}
	addr := serve(t, newID(t), h, nil)
	c := rawClient(edCert)
	if code, err := post(c, addr, pathPullV3, string(mustBody(t, opening()))); err == nil {
		t.Fatalf("an Ed25519 client was served: %d", code)
	}
	if h.calls.Load() != 0 {
		t.Fatal("an Ed25519 client reached the handler")
	}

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

func TestTheTLSKeyIsNotAComponentOfTheIdentity(t *testing.T) {
	t.Parallel()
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
}

func TestAHomeFromVersion04IsRefusedWithAClearMessage(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "identity.key")
	old := []byte(strings.Repeat("ab", 32) + "\n")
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

func TestTheIdentityFileHoldsBothHalvesPrivately(t *testing.T) {
	t.Parallel()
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

func TestTheServerChoosesAES256ForAnIndependentClient(t *testing.T) {
	t.Parallel()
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

func TestACertificateReusingTheIdentitysMLDSAHalfIsRefused(t *testing.T) {
	t.Parallel()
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
