package peer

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
	"github.com/wallter/a2p2/internal/node"
)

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

type OtherMachine struct {
	Want, Got string
}

func (e *OtherMachine) Error() string {
	return fmt.Sprintf("peer: expected node %s, server is %s", core.ShortNode(e.Want), core.ShortNode(e.Got))
}

type Intercepted struct {
	Issuer string
}

func (e *Intercepted) Error() string {
	s := "peer: the certificate presented is not the other machine's own"
	if e.Issuer != "" {
		s += ": it claims the issuer \"" + e.Issuer + "\" (a name anyone can write)"
	}
	return s + "; a2p2 refuses it, because it could not tell the other machine from whatever answers" +
		" (a TLS-inspecting proxy is one possible cause)"
}

const maxIssuerRunes = node.MaxIssuerRunes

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
