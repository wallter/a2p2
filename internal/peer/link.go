package peer

import (
	"crypto/mldsa"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/asn1"
	"errors"
	"fmt"
	_ "unsafe"

	"github.com/wallter/a2p2/internal/core"
)

const (
	LinkCipherSuite = tls.TLS_AES_256_GCM_SHA384
	LinkGroup       = tls.SecP384r1MLKEM1024
)

// WHY: crypto/tls has no TLS 1.3 cipher-suite setting (go.dev/issue/67401); override to AES-256-GCM, verified by checkLink + TestTheLinkNegotiatesAES256AndTheHybridKEM.
//
//go:linkname defaultCipherSuitesTLS13 crypto/tls.defaultCipherSuitesTLS13
var defaultCipherSuitesTLS13 []uint16

//go:linkname defaultCipherSuitesTLS13NoAES crypto/tls.defaultCipherSuitesTLS13NoAES
var defaultCipherSuitesTLS13NoAES []uint16

func init() {
	defaultCipherSuitesTLS13 = []uint16{LinkCipherSuite}
	defaultCipherSuitesTLS13NoAES = []uint16{LinkCipherSuite}
}

var bindingOID = asn1.ObjectIdentifier{2, 25, 1937246109}

const bindingDomain = "a2p2 tls key v3"

type binding struct {
	Key []byte
	Sig []byte
}

func linkTLS() *tls.Config {
	return &tls.Config{
		MinVersion:       tls.VersionTLS13,
		MaxVersion:       tls.VersionTLS13,
		CurvePreferences: []tls.CurveID{LinkGroup},

		VerifyConnection: checkLink,
	}
}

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

func (id *Identity) linkCert() (tls.Certificate, error) {
	id.once.Do(func() { id.cert, id.certErr = selfSigned(id) })
	return id.cert, id.certErr
}
