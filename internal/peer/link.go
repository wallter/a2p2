package peer

// The peer link's cryptography (PROTOCOL section 0, "Peer link"; D75):
// TLS 1.3 only, key exchange SecP384r1MLKEM1024 only, AES-256-GCM only,
// a self-signed certificate of a per-process ML-DSA-87 TLS key that the
// machine's composite identity signed, so the node id is pinned during the
// handshake; then the session proof (session.go) of the identity itself.

import (
	"crypto/mldsa"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/asn1"
	"errors"
	"fmt"
	"net/http"
	_ "unsafe" // go:linkname, below

	"github.com/wallter/a2p2/internal/core"
)

// LinkCipherSuite and LinkGroup are the only cipher suite and key
// exchange a link may negotiate.
const (
	LinkCipherSuite = tls.TLS_AES_256_GCM_SHA384
	LinkGroup       = tls.SecP384r1MLKEM1024
)

// crypto/tls offers no setting for TLS 1.3 cipher suites. These two
// variables are its defaults, marked for go:linkname from other modules
// (go.dev/issue/67401); a2p2 replaces both with AES-256-GCM alone, for
// every TLS 1.3 connection this process makes or accepts. Each handshake
// still checks the suite it got (checkLink), and
// TestTheLinkNegotiatesAES256AndTheHybridKEM fails if a Go release stops
// honouring the override.
//
//go:linkname defaultCipherSuitesTLS13 crypto/tls.defaultCipherSuitesTLS13
var defaultCipherSuitesTLS13 []uint16

//go:linkname defaultCipherSuitesTLS13NoAES crypto/tls.defaultCipherSuitesTLS13NoAES
var defaultCipherSuitesTLS13NoAES []uint16

func init() {
	defaultCipherSuitesTLS13 = []uint16{LinkCipherSuite}
	defaultCipherSuitesTLS13NoAES = []uint16{LinkCipherSuite}
}

// bindingOID names the certificate extension that binds the TLS key to
// the machine's identity (PROTOCOL section 0): an arc under 2.25, which
// needs no registration, with a random 31-bit number in place of a UUID,
// since crypto/x509 refuses arcs of 2^31 or more (D75: to be replaced by
// an arc of a registered enterprise number before a release).
var bindingOID = asn1.ObjectIdentifier{2, 25, 1937246109}

// bindingDomain is the composite signature's domain for the binding.
const bindingDomain = "a2p2 tls key v3"

// binding is the extension's value: the identity's composite public key
// and its signature, under bindingDomain, of the certificate's ML-DSA-87
// public key.
type binding struct {
	Key []byte // core.PublicKeySize bytes
	Sig []byte // core.SignatureSize bytes
}

// linkTLS is the TLS configuration both ends of every link start from;
// callers add certificates and their own peer check.
func linkTLS() *tls.Config {
	return &tls.Config{
		MinVersion:       tls.VersionTLS13,
		MaxVersion:       tls.VersionTLS13,
		CurvePreferences: []tls.CurveID{LinkGroup},
		// Verified again after the handshake: the suite, the group and the
		// peer's key type are what this side asked for, whatever the other
		// side offered.
		VerifyConnection: checkLink,
	}
}

// checkLink refuses a finished handshake that did not use the link's
// suite and group, or whose peer key is not ML-DSA-87.
func checkLink(cs tls.ConnectionState) error {
	if cs.Version != tls.VersionTLS13 {
		return errors.New("peer: the link is not TLS 1.3")
	}
	if cs.CipherSuite != LinkCipherSuite {
		return fmt.Errorf("peer: the link negotiated %s, not %s", tls.CipherSuiteName(cs.CipherSuite), tls.CipherSuiteName(LinkCipherSuite))
	}
	if cs.CurveID != LinkGroup {
		return fmt.Errorf("peer: the link's key exchange is %s, not %s", cs.CurveID, LinkGroup)
	}
	if len(cs.PeerCertificates) > 0 {
		pk, ok := cs.PeerCertificates[0].PublicKey.(*mldsa.PublicKey)
		if !ok || pk.Parameters() != mldsa.MLDSA87() {
			return errors.New("peer: the certificate key is not ML-DSA-87")
		}
	}
	return nil
}

// certKey is the identity a machine certificate names: the composite key
// of its binding extension, whose signature of the certificate's ML-DSA-87
// key is checked when verify is set. It checks the form only; who signed
// the certificate is ownCert's concern.
func certKey(c *x509.Certificate, verify bool) (*core.PublicKey, error) {
	ml, ok := c.PublicKey.(*mldsa.PublicKey)
	if !ok || ml.Parameters() != mldsa.MLDSA87() {
		return nil, errors.New("peer: certificate key is not ML-DSA-87")
	}
	if len(c.URIs)+len(c.DNSNames)+len(c.EmailAddresses)+len(c.IPAddresses) != 0 {
		return nil, errors.New("peer: certificate names more than a machine")
	}
	var raw []byte
	for _, e := range c.Extensions {
		if e.Id.Equal(bindingOID) {
			if raw != nil {
				return nil, errors.New("peer: certificate binds two identities")
			}
			raw = e.Value
		}
	}
	if raw == nil {
		return nil, errors.New("peer: certificate binds no identity")
	}
	var b binding
	if rest, err := asn1.Unmarshal(raw, &b); err != nil || len(rest) != 0 {
		return nil, errors.New("peer: certificate binding is malformed")
	}
	key, err := core.ParsePublicKey(b.Key)
	if err != nil {
		return nil, errors.New("peer: certificate binding names no valid key")
	}
	if subtle.ConstantTimeCompare(ml.Bytes(), b.Key[:core.MLDSAPublicKeySize]) == 1 {
		// RFC 10073 section 9.3: a composite's component is never a key
		// on its own, even when its owner signed the binding.
		return nil, errors.New("peer: certificate key is a component of the identity")
	}
	if verify && !key.Verify(bindingDomain, ml.Bytes(), b.Sig) {
		return nil, errors.New("peer: certificate key is not bound to the identity it names")
	}
	if len(b.Sig) != core.SignatureSize {
		return nil, errors.New("peer: certificate binding is malformed")
	}
	return key, nil
}

// KeyLearner, if the handler has it, keeps the key a join request's
// handshake proved (node.Rooms.LearnKey): how an admin learns the key of a
// machine it will admit.
type KeyLearner interface {
	LearnKey(k *core.PublicKey)
}

// learnKey hands the connection's proven key to kl, then serves next.
func learnKey(kl KeyLearner, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS != nil {
			kl.LearnKey(PeerKey(*r.TLS))
		}
		next.ServeHTTP(w, r)
	})
}

// PeerKey is the identity a finished handshake's certificate names, or
// nil: the key of the binding ownCert accepted during the handshake (not
// checked again here). Only the session proof shows the peer holds it
// (session.go); on the server, a request's proven key is requestKey's.
func PeerKey(cs tls.ConnectionState) *core.PublicKey {
	if len(cs.PeerCertificates) == 0 {
		return nil
	}
	k, err := certKey(cs.PeerCertificates[0], false)
	if err != nil {
		return nil
	}
	return k
}

// linkCert is the certificate this process presents for id: a fresh
// ML-DSA-87 TLS key, made once per process and never written down, that
// is not a component of the identity (RFC 10073 section 9.3 forbids using
// a composite's component alone), self-signed, with the identity's
// binding of it (PROTOCOL section 0).
func (id *Identity) linkCert() (tls.Certificate, error) {
	id.once.Do(func() { id.cert, id.certErr = selfSigned(id) })
	return id.cert, id.certErr
}
