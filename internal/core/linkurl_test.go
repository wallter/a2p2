package core

import (
	"errors"
	"strings"
	"testing"
)

// Each rule of the link URL grammar (PROTOCOL 11.1), accepted and refused.
//
// Requirements: T3; N2
func TestLinkURLGrammar(t *testing.T) {
	long := "/" + strings.Repeat("a", 128)
	for _, u := range []string{
		"https://hub.example",
		"https://hub.example:443",
		"https://hub.example:1024",
		"https://hub.example:65535/a2p2",
		"https://203.0.113.7",
		"https://[2001:db8::7]:8443/x/y.z_w~v-1",
		"https://a-b.c.example" + long,
		"http://127.0.0.1:8080",
		"http://localhost:8080/p",
		"http://[::1]:9000",
	} {
		if _, err := ParseLinkURL(u); err != nil {
			t.Errorf("%s refused: %v", u, err)
		}
	}
	tooLong := "https://" + strings.Repeat("a", 60) + ".example/" + strings.Repeat("b", 128)
	for name, u := range map[string]string{
		"empty":                "",
		"scheme upper case":    "HTTPS://hub.example",
		"scheme ftp":           "ftp://hub.example",
		"no scheme":            "hub.example",
		"no host":              "https://",
		"no host with port":    "https://:8443",
		"user info":            "https://user@hub.example",
		"user info and secret": "https://user:pw@hub.example",
		"query":                "https://hub.example/a?b=c",
		"fragment":             "https://hub.example/a#b",
		"comma":                "https://hub.example,https://other.example",
		"space":                "https://hub.example/a b",
		"tab":                  "https://hub.example\t",
		"non ASCII":            "https://hub.example/é",
		"percent":              "https://hub.example/%2e%2e",
		"backslash":            "https://hub.example\\a",
		"port 80":              "https://hub.example:80",
		"port 1023":            "https://hub.example:1023",
		"port 65536":           "https://hub.example:65536",
		"port 0":               "https://hub.example:0",
		"port leading zero":    "https://hub.example:01024",
		"port plus sign":       "https://hub.example:+443",
		"port empty":           "https://hub.example:",
		"port text":            "https://hub.example:abc",
		"ipv6 without bracket": "https://2001:db8::7",
		"ipv6 zone":            "https://[fe80::1%25eth0]:8443",
		"bracket unclosed":     "https://[::1:8443",
		"bad label":            "https://-a.example",
		"empty label":          "https://a..example",
		"underscore host":      "https://a_b.example",
		"prefix trailing /":    "https://hub.example/a/",
		"prefix only /":        "https://hub.example/",
		"prefix empty segment": "https://hub.example/a//b",
		"prefix dot segment":   "https://hub.example/./a",
		"prefix dotdot":        "https://hub.example/a/../b",
		"prefix bad char":      "https://hub.example/a+b",
		"prefix 129 chars":     "https://hub.example/" + strings.Repeat("a", 129),
		"over 255 bytes":       tooLong + strings.Repeat("c", 255),
		"http to a name":       "http://hub.example:8080",
		"http to public ip":    "http://203.0.113.7:8080",
		"http without port":    "http://127.0.0.1",
		"http on 443":          "http://127.0.0.1:443",
	} {
		_, err := ParseLinkURL(u)
		var le *ErrLinkURL
		if !errors.As(err, &le) {
			t.Errorf("%s: %q accepted or not an ErrLinkURL: %v", name, u, err)
		} else if strings.Contains(err.Error(), "hub.example") {
			t.Errorf("%s: the error carries the URL: %v", name, err)
		}
	}
	// The 255-byte edge.
	edge := "https://" + strings.Repeat("a", 60) + "." + strings.Repeat("b", 60) + "." + strings.Repeat("c", 60) + "/" + strings.Repeat("d", 64)
	if len(edge) != 255 || !ValidLinkURL(edge) || ValidLinkURL(edge+"d") {
		t.Errorf("255-byte edge: len %d valid %v, one more valid %v", len(edge), ValidLinkURL(edge), ValidLinkURL(edge+"d"))
	}
}

// A URL takes apart into its parts and builds the route URLs a client
// dials (the prefix, then /l/v3/<route>).
//
// Requirements: N2
func TestLinkURLPartsAndRoutes(t *testing.T) {
	for _, c := range []struct {
		in, host string
		port     int
		prefix   string
		route    string
	}{
		{"https://hub.example", "hub.example", 0, "", "https://hub.example/l/v3/pull"},
		{"https://hub.example:8443/a2p2/x", "hub.example", 8443, "/a2p2/x", "https://hub.example:8443/a2p2/x/l/v3/pull"},
		{"https://[2001:db8::7]:443", "[2001:db8::7]", 443, "", "https://[2001:db8::7]:443/l/v3/pull"},
	} {
		u, err := ParseLinkURL(c.in)
		if err != nil || u.Scheme != "https" || u.Host != c.host || u.Port != c.port || u.Prefix != c.prefix {
			t.Fatalf("%s: %+v %v", c.in, u, err)
		}
		if u.String() != c.in || u.Route("pull") != c.route {
			t.Errorf("%s: String %q, Route %q", c.in, u.String(), u.Route("pull"))
		}
	}
	if !IsLinkURL("https://x") || !IsLinkURL("http://x") || IsLinkURL("HTTPS://x") || IsLinkURL("x.example:443") || IsLinkURL("") {
		t.Error("IsLinkURL: the kind is the lower-case scheme prefix")
	}
	p, l := SplitAddrs([]string{"a:1", "https://h.example", "b:2"})
	if len(p) != 2 || p[0] != "a:1" || p[1] != "b:2" || len(l) != 1 {
		t.Errorf("SplitAddrs: %v %v", p, l)
	}
}

func linkToken(t *testing.T, addrs, links []string) (string, error) {
	t.Helper()
	fp, _ := KeyFingerprint(nodeA)
	return EncodeToken(Token{Secret: vSecret(), Fingerprint: fp, Addrs: addrs, Links: links})
}

// A token carries host:port addresses and link URLs, comma separated,
// and decodes to the two lists in order; encoding is canonical.
//
// Requirements: T3
func TestTokenWithLinkURLRoundTrips(t *testing.T) {
	for _, c := range []struct{ addrs, links []string }{
		{[]string{"203.0.113.7:7443"}, []string{"https://hub.example/a2p2"}},
		{[]string{"a.example:1", "[2001:db8::7]:7443"}, []string{"https://hub.example", "https://h2.example:8443/x"}},
		{nil, []string{"https://hub.example"}},
		{[]string{"a:1", "b:2", "c:3", "d:4", "e:5", "f:6"}, []string{"https://hub.example", "https://h2.example"}},
	} {
		s, err := linkToken(t, c.addrs, c.links)
		if err != nil {
			t.Fatalf("%v %v: %v", c.addrs, c.links, err)
		}
		got, err := DecodeToken(s)
		if err != nil || strings.Join(got.Addrs, ",") != strings.Join(c.addrs, ",") || strings.Join(got.Links, ",") != strings.Join(c.links, ",") {
			t.Fatalf("%s: %+v %v", s, got, err)
		}
		if again, _ := EncodeToken(got); again != s {
			t.Errorf("not canonical: %s then %s", s, again)
		}
	}
	// A link written before the host:port addresses reads the same, and
	// encodes with them first.
	one, _ := linkToken(t, []string{"203.0.113.7:7443"}, nil)
	at := strings.IndexByte(one, '@') + 1
	got, err := DecodeToken(one[:at] + "https://hub.example,203.0.113.7:7443")
	if err != nil || len(got.Addrs) != 1 || len(got.Links) != 1 {
		t.Fatalf("link first: %+v %v", got, err)
	}
}

// Adding link URLs leaves the 78-character code and the old addresses as
// they were: a token with no link is the token of before, and every token
// of before still decodes.
//
// Requirements: T3
func TestTokenCodeIsUnchangedByLinkURLsAndOldTokensStillParse(t *testing.T) {
	old, err := DecodeToken(protocolExample)
	if err != nil || len(old.Links) != 0 || len(old.Addrs) != 2 {
		t.Fatalf("the protocol example: %+v %v", old, err)
	}
	again, _ := EncodeToken(old)
	if again != protocolExample {
		t.Fatalf("a token with no link changed:\n%s\n%s", again, protocolExample)
	}
	old.Links = []string{"https://hub.example/a2p2"}
	withLink, err := EncodeToken(old)
	if err != nil {
		t.Fatal(err)
	}
	codeEnd := strings.IndexByte(protocolExample, '@')
	if withLink[:codeEnd+1] != protocolExample[:codeEnd+1] {
		t.Fatalf("the code part changed:\n%s", withLink[:codeEnd+1])
	}
	if got := len(strings.ReplaceAll(protocolExample[len(TokenPrefix):codeEnd], "-", "")); got != 78 {
		t.Fatalf("the code is %d characters", got)
	}
	back, err := DecodeToken(withLink)
	if err != nil || back.Secret != old.Secret || back.Fingerprint != old.Fingerprint || len(back.Links) != 1 {
		t.Fatalf("%+v %v", back, err)
	}
}

// At most 8 entries in all and at most 2 link URLs; one at least; each
// entry valid for its kind.
//
// Requirements: T3
func TestTokenLinkLimitsAndRefusals(t *testing.T) {
	h := []string{"https://a.example", "https://b.example", "https://c.example"}
	if _, err := linkToken(t, []string{"a:1"}, h); !errors.Is(err, ErrTokenLinks) {
		t.Errorf("three links: %v", err)
	}
	if _, err := linkToken(t, []string{"a:1", "b:2", "c:3", "d:4", "e:5", "f:6", "g:7"}, h[:2]); !errors.Is(err, ErrTokenAddrs) {
		t.Errorf("nine entries: %v", err)
	}
	if _, err := linkToken(t, nil, nil); !errors.Is(err, ErrTokenAddrs) {
		t.Errorf("no entry: %v", err)
	}
	if _, err := linkToken(t, []string{"https://a.example"}, nil); !errors.Is(err, ErrTokenAddr) {
		t.Errorf("a link in the host:port list: %v", err)
	}
	one, _ := linkToken(t, []string{"a:1"}, nil)
	at := one[:strings.IndexByte(one, '@')+1]
	for name, tail := range map[string]string{
		"three links":         "a:1,https://a.example,https://b.example,https://c.example",
		"http to a name":      "a:1,http://hub.example:8080",
		"user info":           "a:1,https://u@hub.example",
		"query":               "a:1,https://hub.example/a?b",
		"port 80":             "a:1,https://hub.example:80",
		"upper-case scheme":   "a:1,HTTPS://hub.example",
		"trailing comma":      "a:1,https://hub.example,",
		"link with a comma":   "a:1,https://hub.example/a,b",
		"link and nine total": "a:1,b:2,c:3,d:4,e:5,f:6,g:7,h:8,https://hub.example",
	} {
		if _, err := DecodeToken(at + tail); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := DecodeToken(at + "a:1,b:2,c:3,d:4,e:5,f:6,https://a.example,https://b.example"); err != nil {
		t.Errorf("eight entries with two links: %v", err)
	}
	// The join request's own address check is unchanged: a link is no
	// host:port address.
	if ValidAddr("https://hub.example:443") || ValidAddr("https://hub.example") {
		t.Error("ValidAddr takes a link URL")
	}
}
