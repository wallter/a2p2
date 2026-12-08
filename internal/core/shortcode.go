package core

// Short invite codes (Mode P): six Crockford base32 symbols, 30 bits,
// that a joiner resolves into the long token at an admin machine it
// already pins, over pinned mutual TLS. The code is a one-time password
// on an authenticated channel, never a credential on its own.

import (
	"crypto/rand"
	"errors"
	"net"
	"strconv"
	"strings"
)

// ShortCodeLen is the number of symbols in a short code.
const ShortCodeLen = 6

// DefaultPort is the port a short code's host means when it names none:
// the port the daemon listens on by default, which invites carry.
const DefaultPort = 7423

// Errors of ParseShortCode and ParseShortJoin.
var (
	ErrShortCode = errors.New("short code: needs 6 letters and digits, such as K7Q-4MX")
	ErrShortHost = errors.New("short code: the part after @ is not host or host:port")
)

// NewShortCode draws a code from the system's CSPRNG: 6 symbols, canonical
// upper case.
func NewShortCode() string {
	var b [ShortCodeLen]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("a2p2: crypto/rand failed: " + err.Error())
	}
	return ShortCodeFromBytes(b)
}

// ShortCodeFromBytes is the code whose symbols are the low 5 bits of each
// byte of b: a caller with its own source of randomness (tests) uses it.
func ShortCodeFromBytes(b [ShortCodeLen]byte) string {
	out := make([]byte, ShortCodeLen)
	for i, c := range b {
		out[i] = crockford[c&31]
	}
	return string(out)
}

// ParseShortCode reads a code as a person types it: case is ignored, '-'
// and spaces are ignored, I and L read as 1 and O as 0. It returns the
// canonical form (6 upper-case symbols) or ErrShortCode.
func ParseShortCode(s string) (string, error) {
	if len(s) > 4*ShortCodeLen {
		return "", ErrShortCode
	}
	out := make([]byte, 0, ShortCodeLen)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '-' || c == ' ' {
			continue
		}
		v := crockValue(c)
		if v < 0 || len(out) == ShortCodeLen {
			return "", ErrShortCode
		}
		out = append(out, crockford[v])
	}
	if len(out) != ShortCodeLen {
		return "", ErrShortCode
	}
	return string(out), nil
}

// FormatShortCode shows a canonical code to a person: "K7Q-4MX". Anything
// that is not a code is returned as it is.
func FormatShortCode(code string) string {
	c, err := ParseShortCode(code)
	if err != nil {
		return code
	}
	return c[:3] + "-" + c[3:]
}

// ParseShortJoin reads what join is given for a short code: CODE, or
// CODE@host[:port]. hostport is empty without @, and otherwise always
// carries a port (DefaultPort when none is given).
func ParseShortJoin(arg string) (code, hostport string, err error) {
	arg = strings.TrimSpace(arg)
	c, at, found := strings.Cut(arg, "@")
	if code, err = ParseShortCode(c); err != nil {
		return "", "", err
	}
	if !found {
		return code, "", nil
	}
	hp, ok := ShortHost(at)
	if !ok {
		return "", "", ErrShortHost
	}
	return code, hp, nil
}

// ShortHost is a host or host:port with DefaultPort added when it has
// none, and whether the result is a valid address (ValidAddr).
func ShortHost(s string) (string, bool) {
	if s == "" {
		return "", false
	}
	if !ValidAddr(s) {
		host := s
		if len(s) > 2 && s[0] == '[' && s[len(s)-1] == ']' {
			host = s[1 : len(s)-1]
			if !strings.Contains(host, ":") { // only an IPv6 literal goes in brackets
				return "", false
			}
		} else if strings.ContainsAny(s, "[]") {
			return "", false
		}
		s = net.JoinHostPort(host, strconv.Itoa(DefaultPort))
	}
	return s, ValidAddr(s)
}

// LooksLikeShortCode reports whether arg is a short code, CODE or
// CODE@host[:port], rather than a long invite token.
func LooksLikeShortCode(arg string) bool {
	if t := strings.TrimSpace(arg); len(t) >= len(TokenPrefix) && strings.EqualFold(t[:len(TokenPrefix)], TokenPrefix) {
		return false
	}
	_, _, err := ParseShortJoin(arg)
	return err == nil
}
