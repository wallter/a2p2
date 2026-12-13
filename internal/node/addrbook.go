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
// This file holds the book and its entries; learning addresses is in
// addrbook_learn.go and dialling in addrbook_dial.go.

import (
	"slices"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// maxBookNodes bounds the book; beyond it the node heard of longest ago
// is dropped.
const maxBookNodes = 4096

// timeFormat is the time format of PROTOCOL section 0.
const timeFormat = "2006-01-02T15:04:05.000Z"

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
}

type bookEntry struct {
	addrs []store.PeerAddr // in the order they are tried
	seen  time.Time        // when the node was last heard from
	// given are the addresses this machine's person gave (Learn,
	// Replace). In memory only.
	given map[string]bool
}

// canDial says whether this machine holds a way to dial node: a pinned
// (host:port) address. An address the dial rule refuses counts: it is
// tried, fails fast and is noted, and so ages out as a failing address
// does.
func (b *AddrBook) canDial(node string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.m[node]
	return e != nil && len(e.addrs) > 0
}

// rows is what is stored for the node.
func (e *bookEntry) rows(node string) []store.PeerAddr {
	return slices.Clone(e.addrs)
}

// DialAddr is one address to try, and whether it ever completed a pinned
// handshake.
type DialAddr struct {
	Addr string
	Good bool
}

// NewAddrBook returns an empty book kept in memory only.
func NewAddrBook() *AddrBook { return &AddrBook{m: map[string]*bookEntry{}} }
