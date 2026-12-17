package core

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

const (
	MLDSAPublicKeySize = mldsa.MLDSA87PublicKeySize
	MLDSASignatureSize = mldsa.MLDSA87SignatureSize
	P384PublicKeySize  = 97
	P384SignatureSize  = 96
	P384ScalarSize     = 48

	PublicKeySize = MLDSAPublicKeySize + P384PublicKeySize

	SignatureSize = MLDSASignatureSize + P384SignatureSize

	PrivateKeySize = mldsa.PrivateKeySize + P384ScalarSize

	NodeIDSize = 32
)

const (
	compositePrefix = "CompositeAlgorithmSignatures2025"
	compositeLabel  = "COMPSIG-MLDSA87-ECDSA-P384-SHA512"
	nodeDomain      = "a2p2 node v3"
)

type PublicKey struct {
	ml   *mldsa.PublicKey
	ec   *ecdsa.PublicKey
	raw  []byte
	node string
}

type PrivateKey struct {
	ml  *mldsa.PrivateKey
	ec  *ecdsa.PrivateKey
	pub *PublicKey
}

var ErrBadKey = errors.New("core: not a valid ML-DSA-87 and P-384 key")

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

func (k *PrivateKey) Bytes() []byte {
	ec, _ := k.ec.Bytes()
	return append(k.ml.Bytes(), ec...)
}

func (k *PrivateKey) Public() *PublicKey { return k.pub }

func (k *PrivateKey) NodeID() string { return k.pub.node }

func (k *PrivateKey) MLDSA() *mldsa.PrivateKey { return k.ml }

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

func (p *PublicKey) Bytes() []byte { return append([]byte(nil), p.raw...) }

func (p *PublicKey) NodeID() string { return p.node }

func (p *PublicKey) MLDSABytes() []byte { return append([]byte(nil), p.raw[:MLDSAPublicKeySize]...) }
func (p *PublicKey) P384Bytes() []byte  { return append([]byte(nil), p.raw[MLDSAPublicKeySize:]...) }

func (p *PublicKey) MLDSA() *mldsa.PublicKey { return p.ml }

func (p *PublicKey) Equal(q *PublicKey) bool {
	return p != nil && q != nil && subtle.ConstantTimeCompare(p.raw, q.raw) == 1
}

func nodeIDOf(raw []byte) string {
	h := sha512.New384()
	h.Write([]byte(nodeDomain))
	h.Write([]byte{0})
	h.Write(raw)
	return hex.EncodeToString(h.Sum(nil)[:NodeIDSize])
}

func KeyMatchesNode(p *PublicKey, node string) bool {
	return p != nil && subtle.ConstantTimeCompare([]byte(p.node), []byte(node)) == 1
}

func compositeMessage(ctx string, msg []byte) []byte {
	ph := sha512.Sum512(msg)
	out := make([]byte, 0, len(compositePrefix)+len(compositeLabel)+1+len(ctx)+len(ph))
	out = append(out, compositePrefix...)
	out = append(out, compositeLabel...)
	out = append(out, byte(len(ctx)))
	out = append(out, ctx...)
	return append(out, ph[:]...)
}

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

var p384N = elliptic.P384().Params().N

func scalarInRange(x *big.Int) bool { return x.Sign() > 0 && x.Cmp(p384N) < 0 }

func (k *PrivateKey) Sign(ctx string, msg []byte) ([]byte, error) { return k.sign(ctx, msg) }
func (p *PublicKey) Verify(ctx string, msg, sig []byte) bool      { return p.verify(ctx, msg, sig) }

type Keys func(node string) *PublicKey

type KeySet map[string]*PublicKey

func (s KeySet) Add(p *PublicKey) {
	if p != nil {
		s[p.node] = p
	}
}

func (s KeySet) Lookup(node string) *PublicKey { return s[node] }

func DeriveKey(seed []byte) *PrivateKey {
	a := sha512.Sum512(append([]byte("a2p2 test ml-dsa\x00"), seed...))
	for i := byte(0); ; i++ {
		b := sha512.Sum384(append([]byte{'a', '2', 'p', '2', ' ', 'p', '3', '8', '4', 0, i}, seed...))
		if k, err := NewPrivateKey(append(a[:mldsa.PrivateKeySize:mldsa.PrivateKeySize], b[:]...)); err == nil {
			return k
		}
	}
}
