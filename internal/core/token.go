package core

// The pairing token of PROTOCOL section 5.1. It lives in core because
// it is a pure format (no I/O) that the admin side, the joiner side and the
// surfaces all read and write, like ids and records.

import (
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
)

// TokenPrefix starts every token.
const TokenPrefix = "a2p2:"

// Token limits (PROTOCOL 5.1).
const (
	TokenSecretBytes = 16 // 128-bit secret
	TokenFPBytes     = 32 // the admin's node id: 256 bits of SHA-384 of its key
	TokenMaxAddrs    = 8
	TokenMaxAddr     = 255 // bytes in one host:port
	tokenFieldChars  = 26  // 128 bits and 2 zero pad bits in Crockford base32
	tokenFPChars     = 52  // 256 bits and 4 zero pad bits
	tokenChars       = tokenFieldChars + tokenFPChars
)

// Token is a decoded invite token: the secret, the fingerprint of the
// admin key that must answer, and where to reach it: host:port addresses
// (pinned) in Addrs, and at most TokenMaxLinks link URLs (PROTOCOL 11.1)
// in Links, which nothing dials until a person has accepted the invite
// they are in. Together they are 1 to TokenMaxAddrs entries. The secret
// is a credential: never log it, put it in an error or store it.
type Token struct {
	Secret      [TokenSecretBytes]byte
	Fingerprint [TokenFPBytes]byte
	Addrs       []string
	Links       []string
}

// Errors of DecodeToken. None of them carries any part of the token.
var (
	ErrTokenPrefix  = errors.New("token: does not start with the prefix a2p2")
	ErrTokenChars   = errors.New("token: a character is not Crockford base32")
	ErrTokenLength  = errors.New("token: wrong length")
	ErrTokenPadBits = errors.New("token: pad bits are not zero")
	ErrTokenAddrs   = errors.New("token: needs 1 to 8 comma-separated host:port addresses or https:// links")
	ErrTokenAddr    = errors.New("token: an address is not host:port or an https:// link")
	ErrTokenLinks   = errors.New("token: at most 2 https:// links")
)

const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// crockValue maps a character to its value: case is ignored, I and L read
// as 1, O as 0; -1 for anything else (U included).
func crockValue(c byte) int {
	if c >= 'a' && c <= 'z' {
		c -= 'a' - 'A'
	}
	switch c {
	case 'I', 'L':
		return 1
	case 'O':
		return 0
	}
	return strings.IndexByte(crockford, c)
}

// KeyFingerprint is the key fingerprint of section 0: the node id's 32
// bytes, which are already SHA-384 of the composite key with domain
// separation. ok is false for a malformed node id.
func KeyFingerprint(node string) (fp [TokenFPBytes]byte, ok bool) {
	if !isNode(node) {
		return fp, false
	}
	b, err := hex.DecodeString(node)
	if err != nil || len(b) != TokenFPBytes {
		return fp, false
	}
	copy(fp[:], b)
	return fp, true
}

// encodeBits writes b as Crockford base32, big-endian, the last character
// padded with zero bits.
func encodeBits(b []byte) string {
	out := make([]byte, 0, (len(b)*8+4)/5)
	acc, n := uint32(0), 0
	for _, x := range b {
		acc = acc<<8 | uint32(x)
		n += 8
		for n >= 5 {
			n -= 5
			out = append(out, crockford[(acc>>n)&31])
		}
	}
	if n > 0 {
		out = append(out, crockford[(acc<<(5-n))&31])
	}
	return string(out)
}

// decodeBits reads base32 values back into len(out) bytes, refusing a
// wrong count or non-zero pad bits.
func decodeBits(v []int, out []byte) error {
	if len(v) != (len(out)*8+4)/5 {
		return ErrTokenLength
	}
	acc, n, j := uint32(0), 0, 0
	for _, x := range v {
		acc = acc<<5 | uint32(x)
		n += 5
		if n >= 8 {
			n -= 8
			out[j] = byte(acc >> n)
			j++
		}
	}
	if acc&(1<<n-1) != 0 {
		return ErrTokenPadBits
	}
	return nil
}

func encodeField(b [TokenSecretBytes]byte) string { return encodeBits(b[:]) }

// EncodeToken writes t as PROTOCOL 5.1 shows it: the prefix, 78
// upper-case characters in groups of four (the last of two), then @ and
// the addresses: the host:port ones, then the link URLs.
func EncodeToken(t Token) (string, error) {
	if err := checkAddrs(t.Addrs, t.Links); err != nil {
		return "", err
	}
	code := encodeBits(t.Secret[:]) + encodeBits(t.Fingerprint[:])
	var b strings.Builder
	b.WriteString(TokenPrefix)
	for i := 0; i < len(code); i += 4 {
		if i > 0 {
			b.WriteByte('-')
		}
		b.WriteString(code[i:min(i+4, len(code))])
	}
	b.WriteByte('@')
	b.WriteString(strings.Join(append(slices.Clone(t.Addrs), t.Links...), ","))
	return b.String(), nil
}

// DecodeToken reads a token. Surrounding white space is ignored (a pasted
// token often has some); in the code, so are '-' and case, and I, L and O
// read as 1, 1 and 0. It refuses non-zero pad bits, a code that is not 78
// characters, and anything but 1 to 8 addresses, of which at most 2 are
// link URLs. An entry that starts with https:// or http:// is a link (the
// token keeps the order of each kind); the code part is what it was
// before links, so every earlier token reads as it did.
func DecodeToken(s string) (Token, error) {
	s = strings.TrimSpace(s)
	if len(s) < len(TokenPrefix) || !strings.EqualFold(s[:len(TokenPrefix)], TokenPrefix) {
		return Token{}, ErrTokenPrefix
	}
	s = s[len(TokenPrefix):]
	at := strings.IndexByte(s, '@')
	if at < 0 {
		return Token{}, ErrTokenAddrs
	}
	code, addrs := s[:at], s[at+1:]
	vals := make([]int, 0, tokenChars)
	for i := 0; i < len(code); i++ {
		if code[i] == '-' {
			continue
		}
		v := crockValue(code[i])
		if v < 0 {
			return Token{}, ErrTokenChars
		}
		if len(vals) == tokenChars {
			return Token{}, ErrTokenLength
		}
		vals = append(vals, v)
	}
	if len(vals) != tokenChars {
		return Token{}, ErrTokenLength
	}
	var t Token
	var err error
	if err = decodeBits(vals[:tokenFieldChars], t.Secret[:]); err != nil {
		return Token{}, err
	}
	if err = decodeBits(vals[tokenFieldChars:], t.Fingerprint[:]); err != nil {
		return Token{}, err
	}
	t.Addrs, t.Links = SplitAddrs(strings.Split(addrs, ","))
	if err := checkAddrs(t.Addrs, t.Links); err != nil {
		return Token{}, err
	}
	return t, nil
}

// SecretText is the secret as 26 base32 characters, as the token spells
// it. No join request carries it (PROTOCOL 5.2): they carry JoinProof.
func (t Token) SecretText() string { return encodeField(t.Secret) }

// DecodeSecret reads a join request's secret, with DecodeToken's rules.
func DecodeSecret(s string) ([TokenSecretBytes]byte, error) {
	if len(s) != tokenFieldChars {
		return [16]byte{}, ErrTokenLength
	}
	vals := make([]int, tokenFieldChars)
	for i := 0; i < len(s); i++ {
		if vals[i] = crockValue(s[i]); vals[i] < 0 {
			return [16]byte{}, ErrTokenChars
		}
	}
	var out [TokenSecretBytes]byte
	err := decodeBits(vals, out[:])
	return out, err
}

func checkAddrs(addrs, links []string) error {
	if n := len(addrs) + len(links); n < 1 || n > TokenMaxAddrs {
		return ErrTokenAddrs
	}
	if len(links) > TokenMaxLinks {
		return ErrTokenLinks
	}
	for _, a := range addrs {
		if !ValidAddr(a) {
			return ErrTokenAddr
		}
	}
	for _, l := range links {
		if !ValidLinkURL(l) {
			return ErrTokenAddr
		}
	}
	return nil
}

// ValidAddr reports whether a is host:port as a token and a join request
// carry it: at most 255 bytes; the host a DNS name, an IPv4 address or an
// IPv6 address in brackets; the port 1 to 65535 in decimal without leading
// zeros.
func ValidAddr(a string) bool {
	if a == "" || len(a) > TokenMaxAddr {
		return false
	}
	host, port, err := net.SplitHostPort(a)
	if err != nil || host == "" {
		return false
	}
	if p, err := strconv.Atoi(port); err != nil || p < 1 || p > 65535 || strconv.Itoa(p) != port {
		return false
	}
	if strings.HasPrefix(a, "[") {
		ip := net.ParseIP(host)
		return ip != nil && strings.Contains(host, ":") && !strings.Contains(host, "%")
	}
	if strings.Contains(host, ":") {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.To4() != nil
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

// joinProofDomain separates the join proof from any other use of the
// invite secret (PROTOCOL 5.2).
const joinProofDomain = "a2p2 join proof v3"

// JoinProofBytes is the size of a join proof: HMAC-SHA-384.
const JoinProofBytes = sha512.Size384

// JoinProof is what an open or accept carries instead of the invite
// secret (PROTOCOL 5.2): HMAC-SHA-384 keyed by the 16 secret bytes over
// "a2p2 join proof v3", one zero byte, then the joiner's node id and the
// admin's node id, each as its 32 raw bytes (not hex). Someone who reads
// the request learns a proof bound to that joiner's key, which opens the
// invite for no other key. It fails if either id is not a node id.
func JoinProof(secret [TokenSecretBytes]byte, joiner, admin string) ([JoinProofBytes]byte, error) {
	var out [JoinProofBytes]byte
	j, okj := KeyFingerprint(joiner)
	a, oka := KeyFingerprint(admin)
	if !okj || !oka {
		return out, errors.New("join proof: not a node id")
	}
	m := hmac.New(sha512.New384, secret[:])
	m.Write([]byte(joinProofDomain))
	m.Write([]byte{0})
	m.Write(j[:])
	m.Write(a[:])
	copy(out[:], m.Sum(nil))
	return out, nil
}

// CheckJoinProof reports whether proof, 96 lowercase hex, is
// JoinProof(secret, joiner, admin), comparing in constant time.
func CheckJoinProof(secret [TokenSecretBytes]byte, joiner, admin, proof string) bool {
	if !isHex(proof, 2*JoinProofBytes) {
		return false
	}
	got, err := hex.DecodeString(proof)
	if err != nil {
		return false
	}
	want, err := JoinProof(secret, joiner, admin)
	return err == nil && hmac.Equal(got, want[:])
}
