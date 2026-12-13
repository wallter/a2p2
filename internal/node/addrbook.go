package node

// Peers' addresses (PROTOCOL section 0: "addresses are hints, learned
// from the token, a peer's addrs, and peers in responses, stored per member
// and tried most recent success first"). In memory, and with
// LoadAddrBook also in the store's peer_addrs (migration 8), so a machine
// that does not listen can reach its peers after a restart.
//
// Per node, at most MaxAddrs. An address the node gave for itself in its
// own authenticated request takes a slot before one a third party listed,
// and third parties never push one out. An address that completed a
// pinned handshake is good and goes first; one that fails goes after the
// ones that do not; one that has failed for 24 hours over at least 5
// attempts is dropped. Only nodes that are members of a room this machine
// is in are kept (Keep).
//
// Addresses from other machines (Heard, Listed) are kept only if
// RemoteAddrOK holds, and checked again when dialled (Rule, DialTargets);
// addresses this machine's person gave (Learn and Replace: an accepted
// invite, the joins recorded since) are dialled as given. Which addresses
// were given is kept in memory only: an address loaded from the store
// counts as another machine's until a person's invite gives it again
// (Surface.SeedBook, at start), however often it completed a pinned
// handshake; so one a past version kept that the rule refuses is held,
// not dialled (Held says why), and ages out as a failing address does.
//
// Link URLs (https://, PROTOCOL 5.1) are a different kind and live in a
// list of their own per node, never among the host:port addresses. A
// person gives one through an invite (Learn, Replace, and SeedBook from
// the recorded join; kept in peer_addrs, where the https:// prefix is the
// kind) or through config.json link_peers (SetLinkPeers); only those are
// returned by LinkURLs. One another member lists (Heard, Listed) is held
// in memory, at most MaxHeldLinks per node, shown by OfferedLinks and
// never dialled: a machine behind a proxy cannot check where a name
// resolves, so it must not dial names on another machine's word (D71).
//
// This file holds the book and its entries; learning addresses is in
// addrbook_learn.go, dialling in addrbook_dial.go and link URLs in
// addrbook_links.go.

import (
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// maxBookNodes bounds the book; beyond it the node heard of longest ago
// is dropped.
const maxBookNodes = 4096

// Link URLs per node: those a person gave (an invite), and those other
// members offered, which are held and never dialled.
const (
	MaxGivenLinks = core.TokenMaxLinks
	MaxHeldLinks  = 2
)

// Address ageing.
const (
	addrDropAfter = 24 * time.Hour
	addrDropFails = 5
)

// AddrBook is where each node can be reached. Safe for concurrent use;
// an address is never a credential, every connection is pinned to the
// node id.
type AddrBook struct {
	mu sync.Mutex
	m  map[string]*bookEntry
	st *store.Store // nil: in memory only
	// cfg is config.json link_peers: node id to the URL a person gave. It
	// is not part of the entries, so Keep does not drop it.
	cfg map[string]string
	// proxied says whether a dial to an address goes through the proxy a
	// person named (peer.ProxyDialer.Applies); nil: no proxy. A name
	// another machine gave is then never dialled (the proxy would resolve
	// it, out of reach of the address rule).
	proxied func(addr string) bool
}

// SetProxied tells the book which dials go through a proxy (nil: none),
// so that a name another machine gave, which is then skipped and never
// dialled, does not count for or against PinnedFailing. Call before use.
func (b *AddrBook) SetProxied(f func(addr string) bool) {
	b.mu.Lock()
	b.proxied = f
	b.mu.Unlock()
}

// proxySkips: addr of node is a name another machine gave and a proxy
// applies to it, so it is not dialled (peer.PullClient.proxyRefuses).
func (b *AddrBook) proxySkips(node, addr string) bool {
	if b.proxied == nil || !b.proxied(addr) {
		return false
	}
	if _, err := netip.ParseAddrPort(addr); err == nil {
		return false
	}
	e := b.m[node]
	return e == nil || !e.given[addr]
}

// ProxySkips reports whether addr of node is skipped at the dial because
// a proxy applies and it is a name another machine gave.
func (b *AddrBook) ProxySkips(node, addr string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.proxySkips(node, addr)
}

// ProxySkipText is why a held name is not dialled under a proxy.
const ProxySkipText = "a name another machine gave, not dialled through the proxy (the proxy would look it up)"

// LinkBook is what the link client reads of the address book (L4, in
// peer): a person's link URLs for a peer, and whether pinned dialling to
// it is failing.
type LinkBook interface {
	// LinkURLs are peer's link URLs that a person gave, in the order to
	// try them: link_peers first, then those of accepted invites. Never
	// one that another member listed.
	LinkURLs(peer string) []string
	// PinnedFailing reports failing only if peer has at least one pinned
	// (host:port) address that is dialled, and every one of them, good or
	// never verified, has failed since it last worked; since is the
	// earliest first failure among them. Only what Failed records counts
	// (transport failures); an authenticated refusal or an attempt a dial
	// budget skipped never reaches it. Link URLs never count, nor does a
	// name another machine gave while a proxy applies to it (SetProxied):
	// it is skipped, never dialled.
	PinnedFailing(peer string) (since time.Time, failing bool)
}

var _ LinkBook = (*AddrBook)(nil)

type bookEntry struct {
	addrs []store.PeerAddr // in the order they are tried
	seen  time.Time        // when the node was last heard from
	// given are the addresses this machine's person gave (Learn,
	// Replace). In memory only.
	given map[string]bool
	// links are the node's link URLs, given ones first.
	links []linkAddr
}

// linkAddr is one link URL of a node. given: a person gave it. self: the
// node itself listed it (Heard), not a third party.
type linkAddr struct {
	url   string
	given bool
	self  bool
	seen  time.Time
}

// rows is what is stored for the node: its addresses, then the link URLs
// a person gave.
func (e *bookEntry) rows(node string) []store.PeerAddr {
	out := slices.Clone(e.addrs)
	for _, l := range e.links {
		if l.given {
			out = append(out, store.PeerAddr{Node: node, Addr: l.url, Source: store.AddrPeer, Seen: l.seen})
		}
	}
	return out
}

// DialAddr is one address to try, and whether it ever completed a pinned
// handshake.
type DialAddr struct {
	Addr string
	Good bool
}

// NewAddrBook returns an empty book kept in memory only.
func NewAddrBook() *AddrBook { return &AddrBook{m: map[string]*bookEntry{}} }
