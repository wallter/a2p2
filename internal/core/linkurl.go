package core

// The address of the inspectable link (PROTOCOL 11.1): an HTTPS URL, kept
// in its own kind beside host:port. Pure text rules, no I/O and no name
// lookup.

import (
	"net"
	"strconv"
	"strings"
)

// Link URL limits.
const (
	LinkURLMax       = 255 // bytes in all
	LinkPrefixMax    = 128 // characters after the first "/" of the prefix
	TokenMaxLinks    = 2   // link URLs in one token
	linkSchemeHTTPS  = "https://"
	linkSchemeHTTP   = "http://"
	linkRoutesSuffix = "/l/v3/"
)

// ErrLinkURL is the reason a string is not a link URL; it names the rule
// and never carries the URL.
type ErrLinkURL struct{ Why string }

func (e *ErrLinkURL) Error() string { return "link URL: " + e.Why }

func linkErr(why string) error { return &ErrLinkURL{why} }

// LinkURL is a link URL taken apart.
type LinkURL struct {
	Scheme string // "https", or "http" to a loopback address
	Host   string // as written: a DNS name, an IPv4 address, or an IPv6 address in brackets
	Port   int    // 0: the scheme's default (443); http always names one
	Prefix string // "" or "/" and at least one character; never ends in "/"
}

// IsLinkURL reports whether a is written as a link URL (it starts with
// "https://" or "http://") and so is of the link kind, valid or not. The
// scheme is lower case: another spelling is not a link and, not being
// host:port either, is no address at all.
func IsLinkURL(a string) bool {
	return strings.HasPrefix(a, linkSchemeHTTPS) || strings.HasPrefix(a, linkSchemeHTTP)
}

// ValidLinkURL reports whether ParseLinkURL accepts s.
func ValidLinkURL(s string) bool {
	_, err := ParseLinkURL(s)
	return err == nil
}

// ParseLinkURL reads a link URL: `https://host[:port][/prefix]`; host a
// DNS name, an IPv4 address or an IPv6 address in brackets, as in a token;
// port absent (443), 443, or 1024 to 65535, in decimal without leading
// zeros; prefix empty or "/" followed by at most 128 characters of
// A-Za-z0-9._~/- that does not end in "/", has no empty segment and no "."
// or ".." segment (an ingress rewrites those); no user info, query,
// fragment, comma or white space; at most 255 bytes. "http://" is accepted
// only to a loopback address (an IP literal in 127.0.0.0/8 or ::1, or
// "localhost") with a port written out: tests and the lab, so that bodies
// never cross a network in clear text.
func ParseLinkURL(s string) (LinkURL, error) {
	var u LinkURL
	if len(s) > LinkURLMax {
		return u, linkErr("longer than 255 bytes")
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; c <= ' ' || c >= 0x7f || c == ',' || c == '?' || c == '#' || c == '@' || c == '\\' || c == '%' {
			return u, linkErr("a character is not allowed (white space, non-ASCII, , ? # @ \\ %)")
		}
	}
	var rest string
	switch {
	case strings.HasPrefix(s, linkSchemeHTTPS):
		u.Scheme, rest = "https", s[len(linkSchemeHTTPS):]
	case strings.HasPrefix(s, linkSchemeHTTP):
		u.Scheme, rest = "http", s[len(linkSchemeHTTP):]
	default:
		return u, linkErr("not https://")
	}
	auth := rest
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		auth, u.Prefix = rest[:i], rest[i:]
	}
	host, port := auth, ""
	if strings.HasPrefix(auth, "[") {
		end := strings.IndexByte(auth, ']')
		if end < 0 {
			return u, linkErr("unclosed [")
		}
		host, port = auth[:end+1], auth[end+1:]
		if port != "" && port[0] != ':' {
			return u, linkErr("not a port after the host")
		}
	} else if i := strings.IndexByte(auth, ':'); i >= 0 {
		host, port = auth[:i], auth[i:]
	}
	if host == "" {
		return u, linkErr("no host")
	}
	// The host rules are the token's (ValidAddr), tried with a fixed port.
	if !ValidAddr(host + ":443") {
		return u, linkErr("host is not a DNS name, an IPv4 address or an IPv6 address in brackets")
	}
	u.Host = host
	if port != "" {
		p := port[1:]
		n, err := strconv.Atoi(p)
		if err != nil || strconv.Itoa(n) != p || n < 0 {
			return u, linkErr("port is not decimal without leading zeros")
		}
		if n != 443 && (n < 1024 || n > 65535) {
			return u, linkErr("port is 443 or 1024 to 65535")
		}
		u.Port = n
	}
	if u.Scheme == "http" {
		if !loopbackHost(host) {
			return u, linkErr("http:// only to a loopback address")
		}
		if u.Port == 0 || u.Port == 443 {
			return u, linkErr("http:// names its port, 1024 to 65535")
		}
	}
	if err := checkLinkPrefix(u.Prefix); err != nil {
		return u, err
	}
	return u, nil
}

func checkLinkPrefix(p string) error {
	if p == "" {
		return nil
	}
	if len(p) > LinkPrefixMax+1 {
		return linkErr("prefix longer than 128 characters after the first /")
	}
	if p == "/" || p[len(p)-1] == '/' {
		return linkErr("prefix ends in /")
	}
	for i := 0; i < len(p); i++ {
		c := p[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '~' || c == '/' || c == '-') {
			return linkErr("prefix has a character outside A-Za-z0-9._~/-")
		}
	}
	for _, seg := range strings.Split(p[1:], "/") {
		if seg == "" || seg == "." || seg == ".." {
			return linkErr("prefix has an empty, . or .. segment")
		}
	}
	return nil
}

func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// String is the URL as written (without a default port).
func (u LinkURL) String() string {
	s := u.Scheme + "://" + u.Host
	if u.Port != 0 {
		s += ":" + strconv.Itoa(u.Port)
	}
	return s + u.Prefix
}

// Route is the URL of a route: the prefix followed by /l/v3/<route>.
func (u LinkURL) Route(route string) string { return u.String() + linkRoutesSuffix + route }

// SplitAddrs separates a token's or a join record's addresses by kind,
// keeping their order: host:port addresses (pinned) and link URLs.
func SplitAddrs(addrs []string) (pinned, links []string) {
	for _, a := range addrs {
		if IsLinkURL(a) {
			links = append(links, a)
		} else {
			pinned = append(pinned, a)
		}
	}
	return pinned, links
}
