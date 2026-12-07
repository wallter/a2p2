package peer

// The peer link's cryptography (PROTOCOL section 0, "Peer link"; D75):
// TLS 1.3 only, key exchange SecP384r1MLKEM1024 only, AES-256-GCM only,
// and a self-signed ML-DSA-87 certificate that names the machine's
// P-384 key too, so the node id is worked out from the connection alone.

import (
	"crypto/mldsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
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

// p384URIPrefix starts the one URI subject alternative name of a machine
// certificate: the P-384 public key, uncompressed, in lowercase hex.
const p384URIPrefix = "a2p2:p384:"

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

// certKey is the composite key a machine certificate names: its ML-DSA-87
// public key and the P-384 key of its one a2p2:p384: URI. It checks the
// form only; who signed the certificate is ownCert's concern.
func certKey(c *x509.Certificate) (*core.PublicKey, error) {
	ml, ok := c.PublicKey.(*mldsa.PublicKey)
	if !ok || ml.Parameters() != mldsa.MLDSA87() {
		return nil, errors.New("peer: certificate key is not ML-DSA-87")
	}
	if len(c.URIs) != 1 || len(c.DNSNames)+len(c.EmailAddresses)+len(c.IPAddresses) != 0 {
		return nil, errors.New("peer: certificate does not name exactly one P-384 key")
	}
	s := c.URIs[0].String()
	h, ok := strings.CutPrefix(s, p384URIPrefix)
	if !ok || len(h) != 2*core.P384PublicKeySize || strings.ToLower(h) != h {
		return nil, errors.New("peer: certificate does not name exactly one P-384 key")
	}
	p384, err := hex.DecodeString(h)
	if err != nil {
		return nil, errors.New("peer: certificate does not name exactly one P-384 key")
	}
	key, err := core.ParsePublicKey(append(ml.Bytes(), p384...))
	if err != nil {
		return nil, errors.New("peer: certificate keys are not valid")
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

// PeerKey is the composite key a finished handshake proved, or nil: the
// leaf certificate ownCert accepted. A machine may keep it for the node
// id it hashes to (PROTOCOL section 3, keys).
func PeerKey(cs tls.ConnectionState) *core.PublicKey {
	if len(cs.PeerCertificates) == 0 {
		return nil
	}
	k, err := certKey(cs.PeerCertificates[0])
	if err != nil {
		return nil
	}
	return k
}
