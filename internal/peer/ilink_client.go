package peer

// The inspectable link's requester (PROTOCOL 11, DESIGN "The inspectable
// link"): pulls, joins and file transfers over plain HTTPS that a
// network's TLS inspection or a hosting ingress can read, every request
// and every answer signed by machine keys. TLS here is ordinary, verified
// against the system's roots; it does not authenticate members, the
// signatures do.
//
// The order of one attempt (PROTOCOL 11.7, "Client order"): the status
// line and headers (at most 16 KiB; any content coding refuses it); the
// envelope head (at most 12,500 bytes); cheap binding checks (route, rh,
// node, aud, st, run); the signature; only then BODY and CHUNK, within
// the directional limits and a global budget of buffered bytes, checked
// against h, ch and cl; only then is anything handed to the node. An
// answer that is unsigned or does not verify is never data and never a
// refusal: at most it is a hint for one recovery per logical call.
//
// This file holds the client, its state and dial; attempts and calls are
// in ilink_attempt.go, the routes in ilink_routes.go and the pacing in
// ilink_hold.go.

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

// Limits and times of the link client. Variables so tests can shorten
// them.
var (
	// ilinkTimeout bounds one request other than a waiting pull (which
	// adds its wait_ms) and a join or file transfer (their own below).
	ilinkTimeout      = 30 * time.Second
	ilinkHelloTimeout = 15 * time.Second
	// ilinkHelloMaxRTT: a hello answer whose round trip took longer sets
	// no clock offset (PROTOCOL 11.7: the error is then at most 5 s).
	ilinkHelloMaxRTT = 10 * time.Second
	// ilinkHelloEvery: at most one recovery hello per (peer, URL) this often.
	ilinkHelloEvery = 10 * time.Second
	// ilinkBodyBudget is the most bytes of answer bodies buffered at once,
	// for every peer and URL together.
	ilinkBodyBudget int64 = 64 << 20
	// ilinkBufSize is the reader's buffer: the head (12,500 bytes) fits.
	ilinkBufSize = 16 << 10
)

// Hint codes of an unsigned 401 (PROTOCOL 11.7, 11.11).
const (
	hintClockSkew  = "clock_skew"
	hintStaleRun   = "stale_run"
	hintUnknownKey = "unknown_key"
)

// ILinkError is an attempt or a call over the link that ended without a
// usable signed answer: a transport failure, backed off as one (PROTOCOL
// 4.6). Reason is short text for status; it never holds a body.
type ILinkError struct {
	URL    string
	Reason string
}

func (e *ILinkError) Error() string { return "link " + e.URL + ": " + e.Reason }

// IsILinkTransportFailure reports whether err is a link transport failure.
func IsILinkTransportFailure(err error) bool {
	var e *ILinkError
	return errors.As(err, &e)
}

// ILinkClient is the link's requester: node.PullTransport-like calls
// addressed by link URL, used by the Chooser. Safe for concurrent use.
type ILinkClient struct {
	id   *Identity
	self string
	// Proxy, if set, carries the dials it applies to through an HTTP
	// proxy a person named (L5's ProxyDialer, raw tunnel; TLS to the link
	// URL's host runs inside it). Set before use.
	Proxy *ProxyDialer
	// Resolve looks up a link URL's host when no proxy applies; nil: the
	// system's resolver. Set before use.
	Resolve node.Resolver

	now    func() time.Time // wall clock with its monotonic reading
	roots  *x509.CertPool   // nil: the system's roots (tests set theirs)
	anyIP  bool             // tests: an https URL may resolve to loopback
	hc     *http.Client
	budget *byteBudget

	mu    sync.Mutex
	urls  map[[2]string]*ilinkURL // per (peer, URL): run, offset, key
	holds map[string]*holdEstimate
}

// ilinkURL is what the client knows of one (peer, URL) from that URL's
// last live hello. Fields other than mu are guarded by the client's mu.
type ilinkURL struct {
	hello   sync.Mutex // one hello at a time per (peer, URL)
	key     *core.PublicKey
	run     string
	offset  time.Duration
	gen     uint64    // counts hellos installed
	helloAt time.Time // when the last hello was sent (monotonic)
	sendKey bool      // an unknown_key hint was seen: requests carry key
}

// ilinkSnap is the state an attempt was built from.
type ilinkSnap struct {
	key     *core.PublicKey
	run     string
	offset  time.Duration
	gen     uint64
	sendKey bool
}

// NewILinkClient makes a link client for id.
func NewILinkClient(id *Identity) *ILinkClient {
	c := &ILinkClient{id: id, self: id.NodeID(), now: time.Now, budget: newByteBudget(ilinkBodyBudget),
		urls: map[[2]string]*ilinkURL{}, holds: map[string]*holdEstimate{}}
	c.hc = c.newHTTPClient()
	return c
}

func (c *ILinkClient) newHTTPClient() *http.Client {
	protos := new(http.Protocols)
	protos.SetHTTP1(true)
	protos.SetHTTP2(true) // when the TLS ALPN gives it
	dialer := &net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}
	tr := &http.Transport{
		Proxy: nil, // never from the environment: the dial below names the proxy
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return c.dial(ctx, dialer, network, addr)
		},
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: c.roots},
		// Identity coding only: no Accept-Encoding is sent and nothing is
		// decompressed; a coded answer is refused (readAnswer).
		DisableCompression:     true,
		MaxResponseHeaderBytes: core.ILinkAnswerHeaders,
		IdleConnTimeout:        pullIdleTimeout,
		Protocols:              protos,
		// HTTP/2 buffers answer bytes before readAnswer reserves them:
		// small windows keep that bounded (one connection per URL).
		HTTP2: &http.HTTP2Config{MaxReceiveBufferPerConnection: 1 << 20, MaxReceiveBufferPerStream: 512 << 10,
			SendPingTimeout: 30 * time.Second, PingTimeout: 15 * time.Second},
	}
	return &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error {
		return errors.New("redirects are not followed")
	}}
}

// setRoots replaces the roots TLS is verified against (tests).
func (c *ILinkClient) setRoots(p *x509.CertPool) {
	c.roots = p
	c.hc = c.newHTTPClient()
}

// Close closes idle connections.
func (c *ILinkClient) Close() { c.hc.CloseIdleConnections() }

// dial reaches addr, the host:port of a link URL. Through a proxy that
// applies, the proxy resolves the name. Otherwise a name is resolved
// once, here, and refused if every answer is loopback, unspecified or
// link-local (PROTOCOL 11.1); a plain http:// URL, accepted only to a
// loopback address, is dialled as written.
func (c *ILinkClient) dial(ctx context.Context, d *net.Dialer, network, addr string) (net.Conn, error) {
	if c.Proxy.Applies(addr) {
		return c.Proxy.DialContext(ctx, addr)
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if plainLoopback(ctx) {
		return d.DialContext(ctx, network, addr)
	}
	var ips []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = []netip.Addr{ip}
	} else {
		resolve := c.Resolve
		if resolve == nil {
			resolve = node.DefaultResolver
		}
		if ips, err = resolve(ctx, host); err != nil {
			return nil, err
		}
	}
	var last error = errors.New("the name gives no address that may be dialled (loopback, unspecified or link-local)")
	for _, ip := range ips {
		ip = ip.Unmap()
		if !c.anyIP && (ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()) {
			continue
		}
		conn, err := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		last = err
		if ctx.Err() != nil {
			break
		}
	}
	return nil, last
}

type plainKey struct{}

// attemptStartKey carries where a call records when its last attempt
// (not a hello) was sent: the waiting pull's elapsed time.
type attemptStartKey struct{}

// plainLoopback: the request is to an http:// link URL, which the grammar
// accepts only to a loopback address.
func plainLoopback(ctx context.Context) bool { v, _ := ctx.Value(plainKey{}).(bool); return v }

func (c *ILinkClient) state(peer, u string) *ilinkURL {
	c.mu.Lock()
	defer c.mu.Unlock()
	k := [2]string{peer, u}
	s := c.urls[k]
	if s == nil {
		if len(c.urls) >= 4*maxClients {
			for o := range c.urls {
				delete(c.urls, o)
				break
			}
		}
		s = &ilinkURL{}
		c.urls[k] = s
	}
	return s
}

func (c *ILinkClient) snap(s *ilinkURL) ilinkSnap {
	c.mu.Lock()
	defer c.mu.Unlock()
	return ilinkSnap{key: s.key, run: s.run, offset: s.offset, gen: s.gen, sendKey: s.sendKey}
}
