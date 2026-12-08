package core

// Machine keys and composite signatures (PROTOCOL section 0, D75).
//
// A machine key is a pair: ML-DSA-87 (FIPS 204) and ECDSA over P-384.
// Records and log entries are signed by both halves and a signature is
// valid only when both halves are. The construction is that of RFC 10073
// (draft-ietf-lamps-pq-composite-sigs), MLDSA87-ECDSA-P384-SHA512, with
// one deviation: the ECDSA half is the fixed 96-byte r‖s, not DER.

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"math/big"
)

// Sizes of the composite key and signature (PROTOCOL section 0).
const (
	MLDSAPublicKeySize = mldsa.MLDSA87PublicKeySize // 2,592
	MLDSASignatureSize = mldsa.MLDSA87SignatureSize // 4,627
	P384PublicKeySize  = 97                         // uncompressed point: 0x04 ‖ X ‖ Y
	P384SignatureSize  = 96                         // r ‖ s, 48 bytes each, big-endian
	P384ScalarSize     = 48

	// PublicKeySize is the composite public key: ML-DSA-87 key ‖ P-384 point.
	PublicKeySize = MLDSAPublicKeySize + P384PublicKeySize // 2,689
	// SignatureSize is the composite signature: ML-DSA-87 ‖ r ‖ s.
	SignatureSize = MLDSASignatureSize + P384SignatureSize // 4,723
	// PrivateKeySize is the stored private key: ML-DSA-87 seed ‖ P-384 scalar.
	PrivateKeySize = mldsa.PrivateKeySize + P384ScalarSize // 80
	// NodeIDSize is the node id in bytes (64 hex characters).
	NodeIDSize = 32
)

// Composite signature constants of RFC 10073 section 2 and its
// MLDSA87-ECDSA-P384-SHA512 row.
const (
	compositePrefix = "CompositeAlgorithmSignatures2025"
	compositeLabel  = "COMPSIG-MLDSA87-ECDSA-P384-SHA512"
	nodeDomain      = "a2p2 node v3"
)

// PublicKey is a machine's composite public key. It is immutable.
type PublicKey struct {
	ml   *mldsa.PublicKey
	ec   *ecdsa.PublicKey
	raw  []byte // PublicKeySize bytes
	node string
}

// PrivateKey is a machine's composite private key. It is immutable and
// safe for concurrent use. Never log it.
type PrivateKey struct {
	ml  *mldsa.PrivateKey
	ec  *ecdsa.PrivateKey
	pub *PublicKey
}

// ErrBadKey is returned for a key encoding that is not a valid composite key.
var ErrBadKey = errors.New("core: not a valid ML-DSA-87 and P-384 key")

// GenerateKey makes a new machine key from crypto/rand.
func GenerateKey() (*PrivateKey, error) {
	seed := make([]byte, PrivateKeySize)
	if _, err := rand.Read(seed[:mldsa.PrivateKeySize]); err != nil {
		return nil, err
	}
	ec, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		return nil, err
	}
	b, err := ec.Bytes()
	if err != nil {
		return nil, err
	}
	copy(seed[mldsa.PrivateKeySize:], b)
	return NewPrivateKey(seed)
}

// NewPrivateKey decodes the 80 bytes PrivateKey.Bytes returns: the
// ML-DSA-87 seed (32 bytes) then the P-384 scalar (48 bytes, big-endian).
func NewPrivateKey(b []byte) (*PrivateKey, error) {
	if len(b) != PrivateKeySize {
		return nil, ErrBadKey
	}
	ml, err := mldsa.NewPrivateKey(mldsa.MLDSA87(), b[:mldsa.PrivateKeySize])
	if err != nil {
		return nil, ErrBadKey
	}
	ec, err := ecdsa.ParseRawPrivateKey(elliptic.P384(), b[mldsa.PrivateKeySize:])
	if err != nil {
		return nil, ErrBadKey
	}
	pt, err := ec.PublicKey.Bytes()
	if err != nil {
		return nil, ErrBadKey
	}
	pub, err := ParsePublicKey(append(ml.PublicKey().Bytes(), pt...))
	if err != nil {
		return nil, err
	}
	return &PrivateKey{ml: ml, ec: ec, pub: pub}, nil
}

// Bytes is the private key's storage form (PrivateKeySize bytes). It is a
// secret: write it only to a file of mode 0600.
func (k *PrivateKey) Bytes() []byte {
	ec, _ := k.ec.Bytes() // a parsed P-384 key always encodes
	return append(k.ml.Bytes(), ec...)
}

// Public returns the composite public key.
func (k *PrivateKey) Public() *PublicKey { return k.pub }

// NodeID is the key's node id (PROTOCOL section 0).
func (k *PrivateKey) NodeID() string { return k.pub.node }

// MLDSA is the ML-DSA-87 half. Never use it on its own (RFC 10073
// section 9.3): the peer link has a TLS key of its own. Tests use it to
// play someone who holds this half alone.
func (k *PrivateKey) MLDSA() *mldsa.PrivateKey { return k.ml }

// ParsePublicKey decodes a composite public key: PublicKeySize bytes,
// the ML-DSA-87 encoding then an uncompressed P-384 point on the curve.
func ParsePublicKey(b []byte) (*PublicKey, error) {
	if len(b) != PublicKeySize {
		return nil, ErrBadKey
	}
	ml, err := mldsa.NewPublicKey(mldsa.MLDSA87(), b[:MLDSAPublicKeySize])
	if err != nil {
		return nil, ErrBadKey
	}
	ec, err := ecdsa.ParseUncompressedPublicKey(elliptic.P384(), b[MLDSAPublicKeySize:])
	if err != nil {
		return nil, ErrBadKey
	}
	raw := append([]byte(nil), b...)
	return &PublicKey{ml: ml, ec: ec, raw: raw, node: nodeIDOf(raw)}, nil
}

// Bytes is the composite encoding (PublicKeySize bytes). The caller may
// not change it.
func (p *PublicKey) Bytes() []byte { return append([]byte(nil), p.raw...) }

// NodeID is the node id this key hashes to.
func (p *PublicKey) NodeID() string { return p.node }

// MLDSABytes and P384Bytes are the two halves' encodings.
func (p *PublicKey) MLDSABytes() []byte { return append([]byte(nil), p.raw[:MLDSAPublicKeySize]...) }
func (p *PublicKey) P384Bytes() []byte  { return append([]byte(nil), p.raw[MLDSAPublicKeySize:]...) }

// MLDSA is the ML-DSA-87 half.
func (p *PublicKey) MLDSA() *mldsa.PublicKey { return p.ml }

// Equal reports whether q is the same key.
func (p *PublicKey) Equal(q *PublicKey) bool {
	return p != nil && q != nil && subtle.ConstantTimeCompare(p.raw, q.raw) == 1
}

// NodeIDOf is the node id of a composite key given as its two halves
// (PROTOCOL section 0): the first 32 bytes of SHA-384("a2p2 node v3" ‖
// 0x00 ‖ ML-DSA-87 key ‖ P-384 point), in lowercase hex. ok is false if a
// half has the wrong length; the halves are not otherwise checked.
func NodeIDOf(mldsaPub, p384Pub []byte) (string, bool) {
	if len(mldsaPub) != MLDSAPublicKeySize || len(p384Pub) != P384PublicKeySize {
		return "", false
	}
	return nodeIDOf(append(append([]byte(nil), mldsaPub...), p384Pub...)), true
}

func nodeIDOf(raw []byte) string {
	h := sha512.New384()
	h.Write([]byte(nodeDomain))
	h.Write([]byte{0})
	h.Write(raw)
	return hex.EncodeToString(h.Sum(nil)[:NodeIDSize])
}

// KeyMatchesNode reports, in constant time, whether p hashes to node.
func KeyMatchesNode(p *PublicKey, node string) bool {
	return p != nil && subtle.ConstantTimeCompare([]byte(p.node), []byte(node)) == 1
}

// compositeMessage is RFC 10073's M' = Prefix ‖ Label ‖ len(ctx) ‖ ctx ‖
// SHA-512(M). ctx is the a2p2 domain of the signed object.
func compositeMessage(ctx string, msg []byte) []byte {
	ph := sha512.Sum512(msg)
	out := make([]byte, 0, len(compositePrefix)+len(compositeLabel)+1+len(ctx)+len(ph))
	out = append(out, compositePrefix...)
	out = append(out, compositeLabel...)
	out = append(out, byte(len(ctx)))
	out = append(out, ctx...)
	return append(out, ph[:]...)
}

// sign is the composite signature of msg under domain ctx (at most 255
// bytes): ML-DSA-87 over M' with context Label, then ECDSA P-384 with
// SHA-384 over M', as r ‖ s.
func (k *PrivateKey) sign(ctx string, msg []byte) ([]byte, error) {
	if len(ctx) > 255 {
		return nil, errors.New("core: signing context too long")
	}
	m := compositeMessage(ctx, msg)
	ms, err := k.ml.Sign(nil, m, &mldsa.Options{Context: compositeLabel})
	if err != nil {
		return nil, err
	}
	d := sha512.Sum384(m)
	r, s, err := ecdsa.Sign(rand.Reader, k.ec, d[:])
	if err != nil {
		return nil, err
	}
	out := make([]byte, SignatureSize)
	copy(out, ms)
	r.FillBytes(out[MLDSASignatureSize : MLDSASignatureSize+P384ScalarSize])
	s.FillBytes(out[MLDSASignatureSize+P384ScalarSize:])
	return out, nil
}

// verify reports whether sig is p's composite signature of msg under ctx.
// Both halves are always checked, and both must hold, unless these exact
// record or entry bytes verified under this key before (the memo,
// verifymemo.go).
func (p *PublicKey) verify(ctx string, msg, sig []byte) bool {
	if p == nil || len(sig) != SignatureSize || len(ctx) > 255 {
		return false
	}
	memo := memoDomain(ctx)
	var key memoKey
	if memo {
		key = memoKeyOf(p, ctx, msg, sig)
		if memoHas(key) {
			verifyRemembered.Add(1)
			return true
		}
	}
	verifyChecked.Add(1)
	m := compositeMessage(ctx, msg)
	mlOK := mldsa.Verify(p.ml, m, sig[:MLDSASignatureSize], &mldsa.Options{Context: compositeLabel}) == nil
	d := sha512.Sum384(m)
	r := new(big.Int).SetBytes(sig[MLDSASignatureSize : MLDSASignatureSize+P384ScalarSize])
	s := new(big.Int).SetBytes(sig[MLDSASignatureSize+P384ScalarSize:])
	// 1 ≤ r, s < n, checked here rather than left to ecdsa.Verify alone.
	inRange := scalarInRange(r) && scalarInRange(s)
	ecOK := ecdsa.Verify(p.ec, d[:], r, s)
	if !mlOK || !inRange || !ecOK {
		return false
	}
	if memo {
		memoAdd(key)
	}
	return true
}

// p384N is the order of the P-384 group.
var p384N = elliptic.P384().Params().N

// scalarInRange reports 1 ≤ x < n for the P-384 order n.
func scalarInRange(x *big.Int) bool { return x.Sign() > 0 && x.Cmp(p384N) < 0 }

// Sign and Verify expose the composite signature for other a2p2 domains
// (none yet besides records and entries; tests use them).
func (k *PrivateKey) Sign(ctx string, msg []byte) ([]byte, error) { return k.sign(ctx, msg) }
func (p *PublicKey) Verify(ctx string, msg, sig []byte) bool      { return p.verify(ctx, msg, sig) }

// Keys finds the public key of a node id for signature checks (PROTOCOL
// section 2, G1): nil when none is known. Any key it returns must hash to
// the node id asked; Verified checks that again.
type Keys func(node string) *PublicKey

// KeySet is a simple Keys built from keys that hash to their node ids.
type KeySet map[string]*PublicKey

// Add records p under its own node id.
func (s KeySet) Add(p *PublicKey) {
	if p != nil {
		s[p.node] = p
	}
}

// Lookup is the Keys of s.
func (s KeySet) Lookup(node string) *PublicKey { return s[node] }

// DeriveKey is a fixed key derived from seed by SHA-512 and SHA-384: for
// tests and fixtures that need the same key every run. A machine's own key
// comes from GenerateKey.
func DeriveKey(seed []byte) *PrivateKey {
	a := sha512.Sum512(append([]byte("a2p2 test ml-dsa\x00"), seed...))
	for i := byte(0); ; i++ {
		b := sha512.Sum384(append([]byte{'a', '2', 'p', '2', ' ', 'p', '3', '8', '4', 0, i}, seed...))
		if k, err := NewPrivateKey(append(a[:mldsa.PrivateKeySize:mldsa.PrivateKeySize], b[:]...)); err == nil {
			return k
		}
	}
}
