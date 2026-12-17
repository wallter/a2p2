package peer

// The node's own certificate: a fresh self-signed key for it, and the
// checks that accept only that one.

import (
	"crypto/mldsa"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
	"unicode"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
)

// ---- certificates ----

// selfSigned makes an in-memory certificate for the node: a new ML-DSA-87
// TLS key, which signs the certificate and the handshake, and the binding
// extension, the identity's composite signature of that key. There is no
// CA: the certificate is only a container that lets TLS carry the binding,
// and the identity is the key. Subject CN is the node id, for a person
// reading a capture. Validity dates are not checked by either side; they
// are set wide so ordinary TLS stacks do not choke on them. Callers use
// Identity.linkCert, which makes one per process.
func selfSigned(id *Identity) (tls.Certificate, error) {
	tlsKey, err := mldsa.GenerateKey(mldsa.MLDSA87())
	if err != nil {
		return tls.Certificate{}, err
	}
	sig, err := id.Key.Sign(bindingDomain, tlsKey.PublicKey().Bytes())
	if err != nil {
		return tls.Certificate{}, err
	}
	ext, err := asn1.Marshal(binding{Key: id.Key.Public().Bytes(), Sig: sig})
	if err != nil {
		return tls.Certificate{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:    serial,
		Subject:         pkix.Name{CommonName: id.NodeID()},
		NotBefore:       now.Add(-24 * time.Hour),
		NotAfter:        now.Add(10 * 365 * 24 * time.Hour),
		KeyUsage:        x509.KeyUsageDigitalSignature,
		ExtKeyUsage:     []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		ExtraExtensions: []pkix.Extension{{Id: bindingOID, Value: ext}},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, tlsKey.PublicKey(), tlsKey)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: tlsKey}, nil
}

// Intercepted is the certificate check's refusal when the far end is not
// a machine's own one-key certificate but something that re-signed it, as a
// TLS-inspecting proxy does: more than one certificate, or a leaf issued by
// a CA or not signed by its own key, with a machine's key as the subject
// (a server that is not an a2p2 machine at all keeps the plain refusal).
type Intercepted struct {
	// Issuer is the leaf's issuer name, from an untrusted certificate:
	// bounded and escaped (node.EscapeDisplay), so it is safe to show.
	Issuer string
}

func (e *Intercepted) Error() string {
	s := "peer: the certificate presented is not the other machine's own"
	if e.Issuer != "" {
		s += ": it claims the issuer \"" + e.Issuer + "\" (a name anyone can write)"
	}
	return s + "; most likely a TLS-inspecting proxy re-signs the connection; a2p2 refuses it, because it could " +
		"not tell the other machine from whatever answers"
}

// maxIssuerRunes bounds the issuer name shown.
const maxIssuerRunes = 64

// issuerText is the name of c's issuer for display: its common name, else
// its first organisation; cut to maxIssuerRunes, then only letters, digits,
// a space and .-_,()&'/@:+ kept, every other character a "?", so no quote,
// line break or control can change what a person reads around it.
func issuerText(c *x509.Certificate) string {
	s := c.Issuer.CommonName
	if s == "" && len(c.Issuer.Organization) > 0 {
		s = c.Issuer.Organization[0]
	}
	r := []rune(s)
	more := len(r) > maxIssuerRunes
	if more {
		r = r[:maxIssuerRunes]
	}
	for i, x := range r {
		if !unicode.IsLetter(x) && !unicode.IsDigit(x) && !strings.ContainsRune(" .-_,()&'/@:+", x) {
			r[i] = '?'
		}
	}
	s = string(r)
	if more {
		s += "..."
	}
	return display.EscapeDisplay(s)
}

// certNode checks that the peer presented exactly one self-signed
// ML-DSA-87 certificate whose key its binding extension's identity signed,
// whose CN is that identity's node id, and returns that node id. crypto/tls
// checks, separately, that the peer holds the TLS key (CertificateVerify);
// the session proof after the handshake shows it holds the identity. What
// is accepted is ownCert's rule alone; a refusal is
// then named *Intercepted when it looks re-signed, which changes only what
// the person is told.
func certNode(rawCerts [][]byte) (string, error) {
	id, err := ownCert(rawCerts)
	if err != nil {
		if reason := certRefusal(rawCerts); reason != nil {
			return "", reason
		}
		return "", err
	}
	return id, nil
}

// ownCert is the acceptance rule.
func ownCert(rawCerts [][]byte) (string, error) {
	if len(rawCerts) != 1 {
		return "", errors.New("peer: want exactly one certificate")
	}
	c, err := x509.ParseCertificate(rawCerts[0])
	if err != nil {
		return "", fmt.Errorf("peer: bad certificate: %w", err)
	}
	if c.SignatureAlgorithm != x509.MLDSA87 {
		return "", errors.New("peer: certificate is not signed with ML-DSA-87")
	}
	if !core.ValidNode(c.Subject.CommonName) {
		return "", errors.New("peer: certificate CN does not match its key")
	}
	key, err := certKey(c, true)
	if err != nil {
		return "", err
	}
	if err := c.CheckSignature(c.SignatureAlgorithm, c.RawTBSCertificate, c.Signature); err != nil {
		return "", errors.New("peer: certificate is not self-signed by its key")
	}
	id := key.NodeID()
	if c.Subject.CommonName != id {
		return "", errors.New("peer: certificate CN does not match its key")
	}
	return id, nil
}

// certRefusal names the reason for a refused certificate, or returns nil
// when there is nothing better to say than the plain refusal. It changes
// only what the person is told.
//
// Intercepted: it looks like a machine's certificate re-signed on the way,
// as a TLS-inspecting proxy does: the leaf still names a machine's key as
// its CN, but it comes with a chain, holds another kind of key, or is not
// signed by its own key. A single certificate signed by its own ML-DSA key
// is not that, whatever its CN; nor is a server whose leaf names no
// machine key.
func certRefusal(rawCerts [][]byte) error {
	if len(rawCerts) == 0 {
		return nil
	}
	c, err := x509.ParseCertificate(rawCerts[0])
	if err != nil || !core.ValidNode(c.Subject.CommonName) {
		return nil
	}
	if _, ok := c.PublicKey.(*mldsa.PublicKey); ok && len(rawCerts) == 1 &&
		c.CheckSignature(c.SignatureAlgorithm, c.RawTBSCertificate, c.Signature) == nil {
		return nil
	}
	return &Intercepted{Issuer: issuerText(c)}
}
