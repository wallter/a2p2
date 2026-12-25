package peer

import (
	"context"
	"crypto/tls"
	"maps"
	"net"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/remote"
)

// Remote Control between computers (PROTOCOL 4c). A call is one POST of
// pathControlV3, answered by the computer that is controlled. It travels over a
// connection that the caller dials or, since the controlled computer may only
// connect out, over a link: a connection the controlled computer opens to the
// caller, on which the roles of HTTP are then the other way round. Either way it
// is the same HTTP/2 request to the same handler, and HTTP/2 pairs each answer
// with its call. None of it shares a connection or a limit with messages.
const (
	pathControlV3 = "/p/v3/control"
	upgradeLink   = "a2p2-link"
)

// controlLimits are the limits of Remote Control, apart from those of messages.
type controlLimits struct {
	rate, burst float64 // calls a second and burst of one computer, counted by the one that answers
	perPeer     int     // calls of one computer answered at a time
	total       int     // and of all; with the two sizes of package remote this bounds the memory
	asked       int     // calls made to one computer at a time; below perPeer, where a call given up counts a moment longer
	links       int     // links held here, one for each computer

	serve  time.Duration // to work out an answer
	header time.Duration // for the first line of an answer, which comes before the work: past it the connection is dead
	call   time.Duration // for a call with everything in it

	// Data on its way on one connection. It bounds how long a big reply can stand in front of a small one or, on a
	// slow line, of a message, and still allows 1.2 MB/s at a round trip of 100 ms.
	window int

	// An idle link carries only the caller's pings. The controlled computer pings if those stop.
	ping, pingBack, pingReply time.Duration
	idle                      time.Duration // after which the caller closes a connection it dialled
}

func defaultControlLimits() controlLimits {
	return controlLimits{rate: 20, burst: 40, perPeer: 8, total: 32, asked: 6, links: 64,
		serve: 20 * time.Second, header: 8 * time.Second, call: 45 * time.Second, window: 128 << 10,
		ping: 30 * time.Second, pingBack: 40 * time.Second, pingReply: 5 * time.Second,
		idle: 2 * time.Minute}
}

// ControlOpts is what a Control needs of the rest of the daemon.
type ControlOpts struct {
	Serve  remote.Serve               // answers the calls of other computers
	Member func(computer string) bool // shares a room with this one now
	Usable func(addr string) bool     // as PullClient.Usable
}

// Control is Remote Control's side of the peer link: the route, the links and
// the calls to other computers. It gives Serve no way to call on (one hop).
type Control struct {
	o   ControlOpts
	lm  controlLimits
	pc  *PullClient // for its rules and budgets of dialling; the connections are apart from the pulls'
	lim *pullLimiter

	mu        sync.Mutex
	links     map[string]*link // by computer: opened by it
	admitting map[string]int   // offers of a link under way, by computer
	dialled   map[string]*link // opened by this one, while calls need it
	busy      map[string]int
	total     int
	asking    map[string]*asking
	closed    bool
}

var _ remote.Link = (*Control)(nil)

func NewControl(id *Identity, book *addrbook.Book, o ControlOpts) *Control {
	return newControl(id, book, o, defaultControlLimits())
}

func newControl(id *Identity, book *addrbook.Book, o ControlOpts, lm controlLimits) *Control {
	pc := NewPullClient(id, book)
	pc.Usable = o.Usable
	return &Control{o: o, lm: lm, pc: pc, lim: newPullLimiter(lm.rate, lm.burst),
		links: map[string]*link{}, admitting: map[string]int{}, dialled: map[string]*link{}, busy: map[string]int{}, asking: map[string]*asking{}}
}

func (lm controlLimits) http2(ping time.Duration) *http.HTTP2Config {
	return &http.HTTP2Config{SendPingTimeout: ping, PingTimeout: lm.pingReply, MaxConcurrentStreams: peerMaxConcurrentStreams,
		MaxReceiveBufferPerConnection: lm.window, MaxReceiveBufferPerStream: lm.window}
}

// Reset drops every connection: after a change of the network none can be trusted.
func (c *Control) Reset() {
	c.mu.Lock()
	all := append(slices.Collect(maps.Values(c.links)), slices.Collect(maps.Values(c.dialled))...)
	c.mu.Unlock()
	for _, l := range all {
		l.close()
	}
}

// Close ends every connection and refuses new ones in both directions.
func (c *Control) Close() {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	c.Reset()
}

func (c *Control) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

// link is a connection on which this computer calls another, whoever opened it.
type link struct {
	conn  net.Conn
	cc    *http.ClientConn
	ended bool // under Control.mu
}

func (l *link) close() { _ = l.conn.Close() }

// watchedConn tells once that it is being closed. As a plain net.Conn it also hides
// that it is TLS, already set up, so that HTTP/2 starts on it at once.
type watchedConn struct {
	net.Conn
	raw   net.Conn // under the TLS
	once  sync.Once
	ended func()
}

func watch(tc *tls.Conn, ended func()) *watchedConn {
	return &watchedConn{Conn: tc, raw: tc.NetConn(), ended: ended}
}

func (w *watchedConn) Close() (err error) {
	w.once.Do(func() {
		w.ended()
		// The farewell of TLS waits for a line that takes nothing more.
		defer time.AfterFunc(250*time.Millisecond, func() { w.raw.Close() }).Stop()
		err = w.Conn.Close()
	})
	return err
}

// use makes conn the connection on which computer is called, kept in the map
// in place of an older one, until it ends or, if idle is set, is not used that long.
func (c *Control) use(in map[string]*link, computer string, conn *tls.Conn, idle time.Duration) *link {
	l := &link{}
	l.conn = watch(conn, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		l.ended = true
		if in[computer] == l {
			delete(in, computer)
		}
	})
	protos := new(http.Protocols)
	protos.SetUnencryptedHTTP2(true)
	tr := &http.Transport{Protocols: protos, HTTP2: c.lm.http2(c.lm.ping), IdleConnTimeout: idle, ResponseHeaderTimeout: c.lm.header,
		DialContext: func(context.Context, string, string) (net.Conn, error) { return l.conn, nil }}
	ctx, cancel := context.WithTimeout(context.Background(), c.lm.header)
	defer cancel()
	cc, err := tr.NewClientConn(ctx, "http", "a2p2:80")
	if err != nil {
		l.close()
		return nil
	}
	l.cc = cc
	c.mu.Lock()
	old, usable := in[computer], !c.closed && !l.ended
	if usable {
		in[computer] = l
	}
	c.mu.Unlock()
	if old != nil {
		old.close()
	}
	if !usable {
		l.close()
		return nil
	}
	return l
}

// linkTo is an open connection to computer: the link it holds here before one dialled.
func (c *Control) linkTo(computer string) *link {
	c.mu.Lock()
	defer c.mu.Unlock()
	if l := c.links[computer]; l != nil {
		return l
	}
	return c.dialled[computer]
}

// admit keeps a place for the link that computer offers, until done is called:
// the link has the place by then, or it failed. A computer has one place, so a
// new link in place of its older one always fits.
func (c *Control) admit(computer string) (done func(), ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, false
	}
	if c.links[computer] == nil && c.admitting[computer] == 0 {
		taken := len(c.links)
		for other := range c.admitting {
			if c.links[other] == nil {
				taken++
			}
		}
		if taken >= c.lm.links {
			return nil, false
		}
	}
	c.admitting[computer]++
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.admitting[computer]--; c.admitting[computer] == 0 {
			delete(c.admitting, computer)
		}
	}, true
}
