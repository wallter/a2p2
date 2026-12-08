package peer

// The per-peer choice between the pinned link and the inspectable link
// (DESIGN "Choosing pinned or link"). With a person's `link` decision and
// a link URL a person gave for a peer:
//   - link only: the link URL alone; pinned addresses are neither tried
//     nor probed;
//   - otherwise pinned, until one predicate holds, the same for pulls,
//     files and restarts: node.LinkBook.PinnedFailing, every pinned
//     address of the peer has failed (only transport failures, as
//     AddrBook.Failed records them). The peer is then in fallback: its
//     calls go to the link alone, so none waits for a pinned timeout, and
//     every pinned address is probed again in the background, one per
//     probe, until one completes the pinned handshake and the peer is on
//     pinned again.
//
// The choice is derived from the address book each time, so a restart in
// fallback starts in fallback. Without a link decision (no ILinkClient)
// the Chooser is the pinned clients alone. Reachability (the last
// verified success and the current failure) is kept apart from the
// transport chosen, for status and alerts.

import (
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

// The transports a peer can be on (node's).
const (
	TransportPinned   = node.TransportPinned
	TransportLink     = node.TransportLink
	TransportFallback = node.TransportFallback
)

// Re-probing in fallback: one probe per peer this often (±20 %).
var (
	reprobeEvery = 15 * time.Minute
	reprobeTick  = time.Minute
)

// ChooserBook is what the Chooser reads and writes of the address book
// (node.AddrBook): the person's link URLs and the predicate, and the
// pinned addresses it probes.
type ChooserBook interface {
	node.LinkBook
	Dial(peer string) []node.DialAddr
	Worked(peer, addr string)
	Failed(peer, addr string, at time.Time)
}

var _ ChooserBook = (*node.AddrBook)(nil)

// ChooserOpts configures a Chooser.
type ChooserOpts struct {
	// Link is the link client; nil: no link decision, pinned alone.
	Link *ILinkClient
	// LinkOnly: the person's decision says only the link.
	LinkOnly bool
	// Prober probes pinned addresses in fallback (its Proxy set as the
	// pull client's); nil: no re-probing.
	Prober *Prober
}

// Chooser implements node.PullTransport, node.FileTransport and
// node.JoinTransport by sending each call to the pinned clients or the
// link client.
type Chooser struct {
	pull  *PullClient
	files *FileClient
	joins *JoinClient
	book  ChooserBook
	o     ChooserOpts
	now   func() time.Time
	start time.Time // when this Chooser began to watch: unreachable from here at most

	mu    sync.Mutex
	peers map[string]*reach
}

var (
	_ node.PullTransport  = (*Chooser)(nil)
	_ node.FileTransport  = (*Chooser)(nil)
	_ node.JoinTransport  = (*Chooser)(nil)
	_ node.ShortTransport = (*Chooser)(nil)
)

// reach is what the Chooser saw of one peer.
type reach struct {
	verified    time.Time // last verified success: a signed answer or a pinned session
	verifiedVia string
	failure     string // the current failure, "" after a success
	failedAt    time.Time
	nextProbe   time.Time
	probed      map[string]time.Time // pinned address: when last probed in fallback
	// dialable is when the peer was first seen with something to dial,
	// zero while it has nothing: unreachable is counted from there.
	dialable time.Time
}

// NewChooser chooses between pc, fc, jc (pinned) and o.Link, reading the
// predicate and link URLs from book.
func NewChooser(pc *PullClient, fc *FileClient, jc *JoinClient, book ChooserBook, o ChooserOpts) *Chooser {
	return &Chooser{pull: pc, files: fc, joins: jc, book: book, o: o, now: time.Now, start: time.Now(), peers: map[string]*reach{}}
}

// route is the transport for peer now, with the link URLs to try and,
// in fallback, since when pinned addresses fail.
func (c *Chooser) route(peer string) (transport string, urls []string, since time.Time) {
	if c.o.Link == nil {
		return TransportPinned, nil, time.Time{}
	}
	urls = c.book.LinkURLs(peer)
	if c.o.LinkOnly {
		return TransportLink, urls, time.Time{} // none: nothing is dialled
	}
	if len(urls) == 0 {
		return TransportPinned, nil, time.Time{}
	}
	if since, failing := c.book.PinnedFailing(peer); failing {
		return TransportFallback, urls, since
	}
	return TransportPinned, urls, time.Time{}
}

func (c *Chooser) entry(peer string) *reach {
	r := c.peers[peer]
	if r == nil {
		if len(c.peers) >= 4*maxClients {
			for k := range c.peers {
				delete(c.peers, k)
				break
			}
		}
		r = &reach{probed: map[string]time.Time{}}
		c.peers[peer] = r
	}
	return r
}

// note records the outcome of a call to peer over via: verified when the
// peer authenticated its answer (data or a signed refusal).
func (c *Chooser) note(ctx context.Context, peer, via string, verified bool, err error) {
	if !verified && ctx.Err() != nil {
		return // the caller gave up (an abandoned waiting pull): no fault of the peer
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.entry(peer)
	now := c.now()
	if verified {
		r.verified, r.verifiedVia, r.failure, r.failedAt = now, via, "", time.Time{}
		return
	}
	if err != nil {
		r.failure, r.failedAt = via+": "+clip(err.Error(), 200), now
	}
}

// touch makes sure peer is known, so that the re-probe sees it; a call
// to it means it has something to dial from now on, if not before.
func (c *Chooser) touch(peer string) {
	c.mu.Lock()
	if r := c.entry(peer); r.dialable.IsZero() {
		r.dialable = c.now()
	}
	c.mu.Unlock()
}

// PeerTransport is a peer's transport and, separately, its reachability.
type PeerTransport = node.PeerTransport

var _ node.TransportView = (*Chooser)(nil)

// Status is peer's transport and reachability (node.TransportView). With
// something to dial (a pinned address, or on the link a URL a person
// gave), UnreachableSince is the last verified success, or when the
// Chooser first saw the peer with something to dial (its start at the
// earliest), whichever is later.
func (c *Chooser) Status(peer string) PeerTransport {
	t, urls, since := c.route(peer)
	out := PeerTransport{Transport: t, FallbackSince: since}
	dialable := len(urls) > 0
	if t == TransportPinned && c.files != nil {
		dialable = c.files.CanDial(peer)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if r := c.peers[peer]; r != nil {
		out.Verified, out.VerifiedVia, out.Failure, out.FailedAt = r.verified, r.verifiedVia, r.failure, r.failedAt
	}
	if !dialable {
		if r := c.peers[peer]; r != nil {
			r.dialable = time.Time{}
		}
		return out
	}
	r := c.entry(peer)
	if r.dialable.IsZero() {
		r.dialable = c.now()
		if r.dialable.Before(c.start) {
			r.dialable = c.start
		}
	}
	out.UnreachableSince = r.dialable
	if out.Verified.After(r.dialable) {
		out.UnreachableSince = out.Verified
	}
	return out
}

// errNoLinkURL: the link only, and no link URL a person gave for the peer.
var errNoLinkURL = &ILinkError{URL: "-", Reason: "no link URL a person gave for this peer"}

// verifiedPull: the peer answered over pinned TLS (data or a refusal).
func verifiedPull(err error) bool {
	var pe *node.PullError
	return err == nil || errors.As(err, &pe)
}

// Pull is node.PullTransport. On pinned, when every pinned address of the
// peer failed in this call (the predicate now holds) and a link URL is
// there, the link is tried in the same call once node.PullAttempt admits
// it, as a further address would be.
func (c *Chooser) Pull(ctx context.Context, peer string, req *node.PullRequest) (*node.PullResponse, error) {
	c.touch(peer)
	t, urls, _ := c.route(peer)
	if t == TransportPinned {
		resp, err := c.pull.Pull(ctx, peer, req)
		c.note(ctx, peer, TransportPinned, verifiedPull(err), err)
		if verifiedPull(err) || ctx.Err() != nil || len(urls) == 0 {
			return resp, err
		}
		if _, failing := c.book.PinnedFailing(peer); !failing {
			return resp, err
		}
		if aerr := node.PullAttempt(ctx); aerr != nil {
			return nil, errors.Join(err, aerr)
		}
		t = TransportFallback
	}
	var last error = errNoLinkURL
	for i, u := range urls {
		if i > 0 {
			if err := node.PullAttempt(ctx); err != nil {
				return nil, errors.Join(last, err)
			}
		}
		resp, err := c.o.Link.Pull(ctx, peer, u, req)
		ok := !IsILinkTransportFailure(err) && verifiedPull(err)
		c.note(ctx, peer, t, ok, err)
		if ok || ctx.Err() != nil {
			return resp, err
		}
		last = err
	}
	return nil, last
}

// GetFile is node.FileTransport's.
func (c *Chooser) GetFile(ctx context.Context, peer string, q node.FileGet) (*node.FileReply, error) {
	c.touch(peer)
	t, urls, _ := c.route(peer)
	if t == TransportPinned {
		rep, err := c.files.GetFile(ctx, peer, q)
		c.note(ctx, peer, TransportPinned, err == nil && rep.Status != 0, err)
		return rep, err
	}
	var last error = errNoLinkURL
	for _, u := range urls {
		rep, err := c.o.Link.GetFile(ctx, peer, u, q)
		c.note(ctx, peer, t, err == nil, err)
		if err == nil || ctx.Err() != nil {
			return rep, err
		}
		last = err
	}
	return nil, last
}

// PutFile is node.FileTransport's. The body is read once, so only the
// first link URL is tried.
func (c *Chooser) PutFile(ctx context.Context, peer string, q node.FilePut, body io.Reader) (int, int64, error) {
	c.touch(peer)
	t, urls, _ := c.route(peer)
	if t == TransportPinned {
		st, have, err := c.files.PutFile(ctx, peer, q, body)
		c.note(ctx, peer, TransportPinned, err == nil && st != 0, err)
		return st, have, err
	}
	if len(urls) == 0 {
		return 0, 0, errNoLinkURL
	}
	st, have, err := c.o.Link.PutFile(ctx, peer, urls[0], q, body)
	c.note(ctx, peer, t, err == nil, err)
	return st, have, err
}

// CanDial is node.FileTransport's: a pinned address that would be
// dialled, or, with the link decision, a link URL a person gave.
func (c *Chooser) CanDial(peer string) bool {
	if t, urls, _ := c.route(peer); t != TransportPinned {
		return len(urls) > 0
	}
	return c.files.CanDial(peer)
}

// WithJoinServer names, for a join over the link, the admin machine's
// node id (the token's fingerprint, which is the node id's bytes): a link
// hello must name its audience before the server's key is known, and
// node.JoinTransport does not carry it. The joiner sets it
// (node.WithJoinServer, which this is).
func WithJoinServer(ctx context.Context, server string) context.Context {
	return node.WithJoinServer(ctx, server)
}

// ErrLinkJoinNoServer: a link URL to join through, without the admin
// machine's node id.
var ErrLinkJoinNoServer = errors.New("peer: a join over a link URL needs the admin machine's node id")

// ErrShortNeedsPinned: a short code is resolved over pinned mutual TLS
// only (PROTOCOL 5.4); a link URL has no short route.
var ErrShortNeedsPinned = errors.New("peer: a short code is resolved only at a host:port address over pinned TLS, not over an HTTPS link; use the full invite")

// Resolve is node.ShortTransport's: the pinned addresses of addrs only,
// through the proxy when one is set. A machine that uses only link URLs
// (--link-only) cannot resolve a short code.
func (c *Chooser) Resolve(ctx context.Context, addrs []string, check func(string) error, body []byte) (node.JoinReply, error) {
	var pinned []string
	for _, a := range addrs {
		if !core.IsLinkURL(a) {
			pinned = append(pinned, a)
		}
	}
	if c.o.LinkOnly || len(pinned) == 0 {
		return node.JoinReply{}, ErrShortNeedsPinned
	}
	return c.joins.Resolve(ctx, pinned, check, body)
}

// Join is node.JoinTransport's: addrs by kind. Link only: the link URLs
// alone. Otherwise the pinned addresses first, then, with the link
// decision, the link URLs. A failed key check stops everything.
func (c *Chooser) Join(ctx context.Context, addrs []string, check func(string) error, body []byte) (node.JoinReply, error) {
	var pinned, links []string
	for _, a := range addrs {
		if core.IsLinkURL(a) {
			if core.ValidLinkURL(a) {
				links = append(links, a)
			}
		} else {
			pinned = append(pinned, a)
		}
	}
	if c.o.Link == nil {
		links = nil
	}
	if c.o.LinkOnly {
		pinned = nil
	}
	last := errors.New("peer: no usable address")
	if len(pinned) > 0 {
		rp, err := c.joins.Join(ctx, pinned, check, body)
		if err == nil || len(links) == 0 || ctx.Err() != nil || isCheckErr(err) {
			return rp, err
		}
		last = err
	}
	server := node.JoinServerOf(ctx)
	for _, u := range links {
		if server == "" {
			return node.JoinReply{}, errors.Join(last, ErrLinkJoinNoServer)
		}
		rp, err := c.o.Link.Join(ctx, u, server, check, body)
		if err == nil || ctx.Err() != nil || !IsILinkTransportFailure(err) {
			return rp, err
		}
		last = err
	}
	return node.JoinReply{}, last
}

// isCheckErr: the join stopped at the key check (the joiner's check
// returns node.ErrWrongKey), which tries nothing further.
func isCheckErr(err error) bool { return errors.Is(err, node.ErrWrongKey) }

// ---- re-probing in fallback ----

// Run probes, until ctx ends, the pinned addresses of peers in fallback:
// one probe per peer every 15 minutes (±20 %), the address probed least
// recently first.
func (c *Chooser) Run(ctx context.Context) {
	if c.o.Link == nil || c.o.LinkOnly || c.o.Prober == nil {
		return
	}
	tk := time.NewTicker(reprobeTick)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			c.reprobe(ctx)
		}
	}
}

// reprobe probes one pinned address of each peer in fallback whose time
// has come.
func (c *Chooser) reprobe(ctx context.Context) {
	c.mu.Lock()
	peers := make([]string, 0, len(c.peers))
	for p := range c.peers {
		peers = append(peers, p)
	}
	c.mu.Unlock()
	now := c.now()
	for _, p := range peers {
		if t, _, _ := c.route(p); t != TransportFallback {
			continue
		}
		c.mu.Lock()
		r := c.entry(p)
		due := !now.Before(r.nextProbe)
		if due {
			r.nextProbe = now.Add(jitter(reprobeEvery))
		}
		c.mu.Unlock()
		if due {
			c.probeOne(ctx, p)
		}
	}
}

func jitter(d time.Duration) time.Duration {
	return d*8/10 + rand.N(d*4/10+1)
}

// probeOne probes the pinned address of peer probed least recently, good
// or never verified, with the dial-back probe (TLS and the session proof,
// no request). One that never completed a handshake is charged to the
// unverified-dial budget; with that spent it is not probed and nothing is
// noted. The result is noted in the book: a success clears its failures,
// which ends the fallback.
func (c *Chooser) probeOne(ctx context.Context, peer string) {
	var cands []node.DialAddr
	for _, d := range c.book.Dial(peer) {
		if c.pull.dialled(peer, d.Addr) {
			cands = append(cands, d)
		}
	}
	if len(cands) == 0 {
		return
	}
	c.mu.Lock()
	r := c.entry(peer)
	slices.SortStableFunc(cands, func(a, b node.DialAddr) int { return r.probed[a.Addr].Compare(r.probed[b.Addr]) })
	d := cands[0]
	r.probed[d.Addr] = c.now()
	c.mu.Unlock()
	// The targets as a pull would dial them: a name another machine gave
	// is looked up here and only addresses the rule allows are probed (a
	// proxy, when it applies, resolves only names a person gave; dialled
	// skipped the others). A name is charged for its lookup, a literal
	// that never completed a handshake for its dial.
	given, _ := c.pull.book.Rule(peer, d.Addr)
	_, perr := netip.ParseAddrPort(d.Addr)
	name := perr != nil
	if (name || !d.Good) && !c.pull.charge(peer) {
		return
	}
	target := d.Addr
	if !c.pull.Proxy.Applies(d.Addr) {
		targets, err := node.DialTargets(ctx, d.Addr, given, c.pull.Resolve)
		if errors.Is(err, node.ErrAddrRefused) {
			return // not dialled: not a failure of the address
		}
		if err != nil {
			c.book.Failed(peer, d.Addr, c.now())
			return
		}
		target = targets[0]
	}
	res := c.o.Prober.Probe(ctx, peer, target)
	switch res.Result {
	case node.ProbeReached:
		c.book.Worked(peer, d.Addr)
		c.note(ctx, peer, TransportPinned, true, nil)
	case node.ProbeNotTried:
	default:
		if ctx.Err() == nil {
			c.book.Failed(peer, d.Addr, c.now())
		}
	}
}
