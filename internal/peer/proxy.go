package peer

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// A person-named HTTP proxy for peer dials. The pinned mutual TLS, and the
// session proof that follows it, run end to end inside the CONNECT tunnel,
// so the proxy sees addresses, sizes and timing and never content. Nothing
// here reads the environment: the caller hands over the proxy a person
// named.

const (
	// proxyMaxHeader bounds the proxy's answer, status line and headers.
	proxyMaxHeader = 8 << 10
	// proxyConnectTimeout bounds the CONNECT exchange when the context has
	// no earlier deadline.
	proxyConnectTimeout = 10 * time.Second
)

// ProxyError is a proxy that answered a CONNECT with something but a 2xx.
// It never holds the proxy's credentials.
type ProxyError struct {
	// Status is the status code the proxy answered.
	Status int
	// Code is "proxy_auth" for 407 and "proxy_refused" otherwise.
	Code string
	// Proxy is the proxy's host:port.
	Proxy string
}

func (e *ProxyError) Error() string {
	if e.Status == 407 {
		return fmt.Sprintf("peer: proxy %s wants credentials that were missing or wrong (407)", e.Proxy)
	}
	return fmt.Sprintf("peer: proxy %s refused the tunnel (status %d)", e.Proxy, e.Status)
}

// ProxyDialer reaches addresses through an HTTP proxy with CONNECT. A nil
// *ProxyDialer applies to nothing. It holds no state after construction and
// is safe for concurrent use.
type ProxyDialer struct {
	addr string // host:port of the proxy
	auth string // value of Proxy-Authorization, or ""
	skip noProxyList
}

// NewProxyDialer returns a dialer for the proxy at proxyURL, which is
// http://[user:password@]host[:port] (port 80 when absent). Addresses that
// noProxy names are not sent through it: a comma separated list of exact
// hosts, domain suffixes (example.com and .example.com both match
// example.com and its subdomains), IP literals, CIDRs, any of them with a
// :port, and * for everything. The matching follows
// golang.org/x/net/http/httpproxy, except that localhost and loopback
// addresses are not exempt unless listed: a person who named a proxy gets
// what they named. Errors never contain the credentials.
func NewProxyDialer(proxyURL, noProxy string) (*ProxyDialer, error) {
	u, err := url.Parse(strings.TrimSpace(proxyURL))
	if err != nil {
		// url.Parse errors quote the whole string, credentials included.
		return nil, errors.New("peer: proxy URL does not parse")
	}
	switch strings.ToLower(u.Scheme) {
	case "http":
	case "https":
		return nil, errors.New("peer: an https:// proxy is not supported; name an http:// proxy (the tunnel is pinned TLS either way)")
	default:
		return nil, errors.New("peer: proxy URL must be http://host[:port]")
	}
	if u.Hostname() == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("peer: proxy URL must be http://[user:password@]host[:port] and nothing more")
	}
	port := u.Port()
	if port == "" {
		port = "80"
	} else if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return nil, errors.New("peer: proxy URL has a bad port")
	}
	p := &ProxyDialer{addr: net.JoinHostPort(u.Hostname(), port), skip: parseNoProxy(noProxy)}
	if u.User != nil {
		user := u.User.Username()
		pass, _ := u.User.Password()
		if hasCtl(user) || hasCtl(pass) {
			return nil, errors.New("peer: proxy credentials hold a control character")
		}
		p.auth = "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
	}
	return p, nil
}

// String names the proxy without its credentials.
func (p *ProxyDialer) String() string {
	if p == nil {
		return "none"
	}
	return "http://" + p.addr
}

// Applies reports whether a dial to addr (host:port) goes through the
// proxy: there is a proxy and noProxy does not name addr.
func (p *ProxyDialer) Applies(addr string) bool {
	return p != nil && !p.skip.matches(addr)
}

// DialContext opens a tunnel to addr (host:port) through the proxy and
// returns the raw connection, to carry the caller's TLS. ctx bounds the
// whole exchange, the connect to the proxy included. A name in addr is
// resolved by the proxy.
func (p *ProxyDialer) DialContext(ctx context.Context, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" || port == "" || hasCtl(addr) || strings.ContainsAny(addr, " \t") {
		return nil, errors.New("peer: not a host:port to tunnel to")
	}
	conn, err := (&net.Dialer{Timeout: dialTimeout}).DialContext(ctx, "tcp", p.addr)
	if err != nil {
		return nil, err
	}
	// The deadline covers the exchange; a cancelled context closes the
	// connection under a blocked read.
	// The caller's deadline is enforced by the context closing the
	// connection, so it is reported as the context's error; the socket
	// deadline is the proxy's own time to answer.
	_ = conn.SetDeadline(time.Now().Add(proxyConnectTimeout))
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	fail := func(err error) (net.Conn, error) {
		stop()
		conn.Close()
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		return nil, err
	}
	target := net.JoinHostPort(host, port)
	req := "CONNECT " + target + " HTTP/1.1\r\nHost: " + target + "\r\n"
	if p.auth != "" {
		req += "Proxy-Authorization: " + p.auth + "\r\n"
	}
	req += "\r\n"
	if _, err := conn.Write([]byte(req)); err != nil {
		return fail(fmt.Errorf("peer: proxy %s: %w", p.addr, err))
	}
	status, err := readProxyStatus(conn)
	if err != nil {
		return fail(fmt.Errorf("peer: proxy %s: %w", p.addr, err))
	}
	if status < 200 || status > 299 {
		code := "proxy_refused"
		if status == 407 {
			code = "proxy_auth"
		}
		return fail(&ProxyError{Status: status, Code: code, Proxy: p.addr})
	}
	if !stop() {
		// The context ended while the answer was read.
		conn.Close()
		return nil, ctx.Err()
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

// readProxyStatus reads the answer up to the blank line, one byte at a
// time so that nothing of the tunnel that may follow is consumed, and
// returns the status code. The status line is checked when it arrives
// (HTTP/1.0 or 1.1, three digits), so that something that is not a proxy
// is not waited on. More than proxyMaxHeader bytes is an error.
func readProxyStatus(c net.Conn) (int, error) {
	var buf []byte
	one := make([]byte, 1)
	code := 0
	for len(buf) < proxyMaxHeader {
		if _, err := c.Read(one); err != nil {
			return 0, fmt.Errorf("no complete answer to CONNECT: %w", err)
		}
		buf = append(buf, one[0])
		n := len(buf)
		if code == 0 && n >= 2 && string(buf[n-2:]) == "\r\n" {
			code = parseProxyStatusLine(string(buf[:n-2]))
			if code == 0 {
				return 0, errors.New("answer to CONNECT is not an HTTP status line")
			}
		}
		if code != 0 && n >= 4 && string(buf[n-4:]) == "\r\n\r\n" {
			return code, nil
		}
	}
	return 0, fmt.Errorf("answer to CONNECT is longer than %d bytes", proxyMaxHeader)
}

// parseProxyStatusLine returns the code of "HTTP/1.x ddd[ text]", or 0.
func parseProxyStatusLine(line string) int {
	f := strings.SplitN(line, " ", 3)
	if len(f) < 2 || (f[0] != "HTTP/1.1" && f[0] != "HTTP/1.0") || len(f[1]) != 3 {
		return 0
	}
	code := 0
	for _, r := range f[1] {
		if r < '0' || r > '9' {
			return 0
		}
		code = code*10 + int(r-'0')
	}
	if code < 100 {
		return 0
	}
	return code
}

func hasCtl(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// ---- NO_PROXY ----

type noProxyEntry struct {
	all    bool
	ip     netip.Addr
	cidr   netip.Prefix
	domain string // ".example.com"
	both   bool   // domain also matches example.com itself
	port   string
}

type noProxyList []noProxyEntry

func parseNoProxy(s string) noProxyList {
	var out noProxyList
	for _, f := range strings.Split(s, ",") {
		f = strings.ToLower(strings.TrimSpace(f))
		if f == "" {
			continue
		}
		if f == "*" {
			return noProxyList{{all: true}}
		}
		if pf, err := netip.ParsePrefix(f); err == nil {
			if a := pf.Addr(); a.Is4In6() && pf.Bits() >= 96 {
				// A mapped prefix is the IPv4 one, as addresses are unmapped.
				pf = netip.PrefixFrom(a.Unmap(), pf.Bits()-96)
			}
			out = append(out, noProxyEntry{cidr: pf.Masked()})
			continue
		}
		var e noProxyEntry
		host := f
		if h, p, err := net.SplitHostPort(f); err == nil {
			host, e.port = h, p
		}
		host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
		if host == "" {
			continue
		}
		if ip, err := netip.ParseAddr(host); err == nil {
			e.ip = ip.Unmap()
			out = append(out, e)
			continue
		}
		host = strings.TrimPrefix(host, "*")
		if !strings.HasPrefix(host, ".") {
			e.both = true
			host = "." + host
		}
		e.domain = host
		out = append(out, e)
	}
	return out
}

func (l noProxyList) matches(addr string) bool {
	if len(l) == 0 {
		return false
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	host = strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"))
	ip, ipErr := netip.ParseAddr(host)
	ip = ip.Unmap()
	for _, e := range l {
		if e.all {
			return true
		}
		if e.port != "" && e.port != port {
			continue
		}
		switch {
		case e.cidr.IsValid():
			if ipErr == nil && e.cidr.Contains(ip) {
				return true
			}
		case e.ip.IsValid():
			if ipErr == nil && e.ip == ip {
				return true
			}
		default:
			if ipErr != nil && (strings.HasSuffix(host, e.domain) || e.both && host == e.domain[1:]) {
				return true
			}
		}
	}
	return false
}
