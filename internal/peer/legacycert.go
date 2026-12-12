package peer

// a2p2:legacy-crypto: names a refused certificate of a2p2 0.4.0 or older, whose machine id was an Ed25519 key; it is never accepted

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/hex"
	"errors"

	"github.com/wallter/a2p2/internal/node"
)

var errLegacyCert = errors.New(node.LegacyAdvice)

// isLegacyCert says whether c is the certificate a machine running a2p2
// 0.4.0 or older made for itself: its CN is its own Ed25519 key, which
// signed it.
func isLegacyCert(c *x509.Certificate) bool {
	pub, ok := c.PublicKey.(ed25519.PublicKey)
	return ok && bytes.Equal(c.RawIssuer, c.RawSubject) && c.Subject.CommonName == hex.EncodeToString(pub) &&
		c.CheckSignature(c.SignatureAlgorithm, c.RawTBSCertificate, c.Signature) == nil
}
