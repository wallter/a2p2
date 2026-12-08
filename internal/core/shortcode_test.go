package core

import (
	"crypto/rand"
	"strings"
	"testing"
)

// Short codes read as a person types them and print in one form.
//
// PROTOCOL 5 (short codes)
func TestShortCodeVectors(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"K7Q4MX", "K7Q4MX"},
		{"k7q-4mx", "K7Q4MX"},
		{" K7Q 4MX ", "K7Q4MX"},
		{"k7q--4mx", "K7Q4MX"},
		{"ILO0ZZ", "1100ZZ"},
		{"il-o0zz", "1100ZZ"},
	} {
		got, err := ParseShortCode(c.in)
		if err != nil || got != c.want {
			t.Errorf("ParseShortCode(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	for _, bad := range []string{"", "K7Q4M", "K7Q4MXA", "K7Q4MU", "K7Q4M!", "K7Q_4MX", "a2p2:K7Q4MX", strings.Repeat("-", 100) + "K7Q4MX"} {
		if got, err := ParseShortCode(bad); err == nil {
			t.Errorf("ParseShortCode(%q) = %q, want an error", bad, got)
		}
	}
	if got := FormatShortCode("k7q4mx"); got != "K7Q-4MX" {
		t.Errorf("FormatShortCode = %q", got)
	}
	if got := ShortCodeFromBytes([ShortCodeLen]byte{0, 1, 31, 32, 63, 255}); got != "01Z0ZZ" {
		t.Errorf("ShortCodeFromBytes = %q", got)
	}
	seen := map[string]bool{}
	for range 64 {
		var b [ShortCodeLen]byte
		rand.Read(b[:])
		c := ShortCodeFromBytes(b)
		if p, err := ParseShortCode(c); err != nil || p != c {
			t.Fatalf("ShortCodeFromBytes gave %q, not canonical", c)
		}
		seen[c] = true
	}
	if len(seen) < 60 {
		t.Errorf("64 draws gave %d codes", len(seen))
	}
}

// CODE and CODE@host[:port] are told from a long token; a host without a
// port gets the default one.
func TestParseShortJoin(t *testing.T) {
	for _, c := range []struct{ in, code, host string }{
		{"K7Q-4MX", "K7Q4MX", ""},
		{"k7q4mx@hub.example", "K7Q4MX", "hub.example:7423"},
		{"K7Q-4MX@hub.example:9000", "K7Q4MX", "hub.example:9000"},
		{"K7Q-4MX@10.0.0.2", "K7Q4MX", "10.0.0.2:7423"},
		{"K7Q-4MX@[::1]", "K7Q4MX", "[::1]:7423"},
		{"K7Q-4MX@[::1]:8000", "K7Q4MX", "[::1]:8000"},
	} {
		code, host, err := ParseShortJoin(c.in)
		if err != nil || code != c.code || host != c.host {
			t.Errorf("ParseShortJoin(%q) = %q %q %v", c.in, code, host, err)
		}
		if !LooksLikeShortCode(c.in) {
			t.Errorf("LooksLikeShortCode(%q) = false", c.in)
		}
	}
	for _, bad := range []string{"K7Q-4MX@", "K7Q-4MX@host:0", "K7Q-4MX@host:99999", "K7Q-4MX@a b", "K7Q-4MX@hub.example]", "K7Q-4MX@[hub.example", "K7Q-4MX@[hub.example]", "K7Q@host", "a2p2:K7Q4MX"} {
		if _, _, err := ParseShortJoin(bad); err == nil {
			t.Errorf("ParseShortJoin(%q) accepted", bad)
		}
	}
	var tok Token
	tok.Addrs = []string{"a.example:7423"}
	text, err := EncodeToken(tok)
	if err != nil {
		t.Fatal(err)
	}
	if LooksLikeShortCode(text) || LooksLikeShortCode("A2P2:K7Q4MX") {
		t.Error("a long token looks like a short code")
	}
}
