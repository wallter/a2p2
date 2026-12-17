package core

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

const TokenPrefix = "a2p2:"

const (
	TokenSecretBytes = 16
	TokenFPBytes     = 32
	TokenMaxAddrs    = 8
	TokenMaxAddr     = 255
	tokenFieldChars  = 26
	tokenFPChars     = 52
	tokenChars       = tokenFieldChars + tokenFPChars
)

type Token struct {
	Secret      [TokenSecretBytes]byte
	Fingerprint [TokenFPBytes]byte
	Addrs       []string
}

var (
	ErrTokenPrefix  = errors.New("token: does not start with the prefix a2p2")
	ErrTokenChars   = errors.New("token: a character is not Crockford base32")
	ErrTokenLength  = errors.New("token: wrong length")
	ErrTokenPadBits = errors.New("token: pad bits are not zero")
	ErrTokenAddrs   = errors.New("token: needs 1 to 8 comma-separated host:port addresses")
	ErrTokenAddr    = errors.New("token: an address is not host:port")
)

const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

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

func EncodeToken(t Token) (string, error) {
	if err := checkAddrs(t.Addrs); err != nil {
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
	b.WriteString(strings.Join(slices.Clone(t.Addrs), ","))
	return b.String(), nil
}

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
	t.Addrs = strings.Split(addrs, ",")
	if err := checkAddrs(t.Addrs); err != nil {
		return Token{}, err
	}
	return t, nil
}

func (t Token) SecretText() string { return encodeField(t.Secret) }

func checkAddrs(addrs []string) error {
	if n := len(addrs); n < 1 || n > TokenMaxAddrs {
		return ErrTokenAddrs
	}
	for _, a := range addrs {
		if !ValidAddr(a) {
			return ErrTokenAddr
		}
	}
	return nil
}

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

const joinProofDomain = "a2p2 join proof v3"

const JoinProofBytes = sha512.Size384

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
