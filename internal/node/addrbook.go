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

import (
	"context"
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

// LoadAddrBook returns the book stored in st, which it keeps up to date.
func LoadAddrBook(ctx context.Context, st *store.Store) (*AddrBook, error) {
	rows, err := st.PeerAddrs(ctx)
	if err != nil {
		return nil, err
	}
	b := &AddrBook{m: map[string]*bookEntry{}, st: st}
	for _, a := range rows {
		e := b.m[a.Node]
		if e == nil {
			e = &bookEntry{}
			b.m[a.Node] = e
		}
		if core.IsLinkURL(a.Addr) {
			// Stored as given by a person; held until SeedBook gives it again.
			if len(e.links) < MaxGivenLinks+MaxHeldLinks && core.ValidLinkURL(a.Addr) {
				e.links = append(e.links, linkAddr{url: a.Addr, seen: a.Seen})
			}
			continue
		}
		e.addrs = append(e.addrs, a)
		if a.Seen.After(e.seen) {
			e.seen = a.Seen
		}
	}
	for _, e := range b.m {
		order(e.addrs)
	}
	return b, nil
}

// Keep drops every node for which member is false (not a member of a
// room this machine is in). Addresses are only ever added for members
// (Exchange.serve, learnPeers); the scheduler calls this as rooms come
// and go.
func (b *AddrBook) Keep(member func(node string) bool) {
	b.mu.Lock()
	var gone []string
	for n := range b.m {
		if !member(n) {
			delete(b.m, n)
			gone = append(gone, n)
		}
	}
	b.mu.Unlock()
	for _, n := range gone {
		b.save(n, nil)
	}
}

// order sorts addresses for dialling: not failing before failing, good
// before not, the node's own before third parties', otherwise as they
// were (the most recent success first).
func order(as []store.PeerAddr) {
	rank := func(a store.PeerAddr) int {
		r := 0
		if a.Fails > 0 {
			r += 4
		}
		if !a.Good {
			r += 2
		}
		if a.Source != store.AddrSelf {
			r++
		}
		return r
	}
	slices.SortStableFunc(as, func(x, y store.PeerAddr) int { return rank(x) - rank(y) })
}

// Learn adds addresses this machine's person gave for node, as a third
// party's (an invite names the admin machine's): only into free slots,
// dialled as given.
func (b *AddrBook) Learn(node string, addrs []string, seen time.Time) {
	b.add(node, addrs, store.AddrPeer, seen, true, false)
}

// Replace sets addresses for node as its own, dialled as given: what it
// no longer lists of its own is dropped, and its own take slots before
// third parties'. For addresses this machine was given; another
// machine's word goes through Heard.
func (b *AddrBook) Replace(node string, addrs []string, seen time.Time) {
	b.add(node, addrs, store.AddrSelf, seen, true, false)
}

// Heard sets the addresses node gave for itself in its own authenticated
// request, as Replace does, keeping only those RemoteAddrOK accepts. A
// list of which none is kept still replaces node's own earlier list.
func (b *AddrBook) Heard(node string, addrs []string, seen time.Time) {
	if len(addrs) == 0 {
		return
	}
	b.add(node, remoteAddrs(addrs), store.AddrSelf, seen, false, true)
}

// Listed adds addresses a member listed for another member (peers in a
// response), as Learn does, keeping only those RemoteAddrOK accepts.
func (b *AddrBook) Listed(node string, addrs []string, seen time.Time) {
	b.add(node, remoteAddrs(addrs), store.AddrPeer, seen, false, false)
}

// remoteAddrs keeps the addresses RemoteAddrOK accepts, and the link URLs
// that parse (held, never dialled, by add).
func remoteAddrs(addrs []string) []string {
	var out []string
	for _, a := range addrs {
		if core.IsLinkURL(a) {
			if core.ValidLinkURL(a) {
				out = append(out, a)
			}
		} else if RemoteAddrOK(a) {
			out = append(out, a)
		}
	}
	return out
}

// Rule is the one answer to "would this machine dial addr of node", for
// pulls, dial-back requests, file transfers, net check and status. given:
// dial it as written, because this machine's person gave it (an accepted
// invite, Learn and Replace). Nothing else makes an address given: not a
// completed pinned handshake (Good), which says node's key answered there
// once, not that this machine's person asked for it to be dialled.
// refused: why it is not dialled at all (AddrRefusal); empty when it is.
// A name that is not given passes here and is checked again, address by
// address, when it is looked up (DialTargets).
func (b *AddrBook) Rule(node, addr string) (given bool, refused string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.rule(node, addr)
}

func (b *AddrBook) rule(node, addr string) (bool, string) {
	if e := b.m[node]; e != nil && e.given[addr] {
		return true, ""
	}
	return false, AddrRefusal(addr)
}

// HeldAddr is an address held for a node that is not dialled, and why.
type HeldAddr struct {
	Addr string `json:"addr"`
	Why  string `json:"why"`
}

// Held lists node's addresses that are kept but not dialled (Rule), in
// the order they are kept: stored by an earlier version, they go once
// they have failed for a day.
func (b *AddrBook) Held(node string) []HeldAddr {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.m[node]
	if e == nil {
		return nil
	}
	var out []HeldAddr
	for _, a := range e.addrs {
		if _, why := b.rule(node, a.Addr); why != "" {
			out = append(out, HeldAddr{Addr: a.Addr, Why: why})
		} else if b.proxySkips(node, a.Addr) {
			out = append(out, HeldAddr{Addr: a.Addr, Why: ProxySkipText})
		}
	}
	return out
}

// add puts addrs for node from source; given marks them as this
// machine's person's. empty: an empty addrs still replaces node's own.
func (b *AddrBook) add(node string, addrs []string, source string, seen time.Time, given, empty bool) {
	addrs, links := core.SplitAddrs(addrs)
	if len(addrs) == 0 && len(links) == 0 && !empty {
		return
	}
	b.mu.Lock()
	e := b.m[node]
	if e == nil {
		if len(b.m) >= maxBookNodes {
			b.evict()
		}
		e = &bookEntry{}
		b.m[node] = e
	}
	// Both kinds change under this one lock, from one advertisement, so no
	// reader and no later request sees pinned addresses of one list and
	// link URLs of another, and one snapshot is stored.
	persist := e.setLinks(links, source, seen, given, empty)
	if len(addrs) == 0 && !empty {
		rows := e.rows(node)
		if seen.After(e.seen) {
			e.seen = seen
		}
		b.mu.Unlock()
		if persist {
			b.save(node, rows)
		}
		return
	}
	if given && e.given == nil {
		e.given = map[string]bool{}
	}
	before := slices.Clone(e.addrs)
	if source == store.AddrSelf {
		// Its own word replaces its own earlier word.
		e.addrs = slices.DeleteFunc(e.addrs, func(a store.PeerAddr) bool {
			return a.Source == store.AddrSelf && !slices.Contains(addrs, a.Addr)
		})
	}
	for _, a := range addrs {
		if a == "" || len(a) > MaxAddrBytes {
			continue
		}
		if given {
			e.given[a] = true
		}
		if i := slices.IndexFunc(e.addrs, func(p store.PeerAddr) bool { return p.Addr == a }); i >= 0 {
			if source == store.AddrSelf {
				e.addrs[i].Source = store.AddrSelf
			}
			if seen.After(e.addrs[i].Seen) {
				e.addrs[i].Seen = seen
			}
			continue
		}
		pa := store.PeerAddr{Node: node, Addr: a, Source: source, Seen: seen}
		if len(e.addrs) < MaxAddrs {
			e.addrs = append(e.addrs, pa)
			continue
		}
		if source != store.AddrSelf {
			continue // third parties fill free slots only
		}
		// Its own word pushes out the last third-party address.
		for i := len(e.addrs) - 1; i >= 0; i-- {
			if e.addrs[i].Source != store.AddrSelf {
				e.addrs[i] = pa
				break
			}
		}
	}
	order(e.addrs)
	e.trim()
	if seen.After(e.seen) {
		e.seen = seen
	}
	changed := persist || !slices.EqualFunc(before, e.addrs, func(x, y store.PeerAddr) bool {
		return x.Addr == y.Addr && x.Source == y.Source
	})
	rows := e.rows(node)
	b.mu.Unlock()
	if changed {
		b.save(node, rows)
	}
}

func (b *AddrBook) evict() {
	var oldest string
	for n, e := range b.m {
		if oldest == "" || e.seen.Before(b.m[oldest].seen) {
			oldest = n
		}
	}
	delete(b.m, oldest)
}

// save writes node's addresses through to the store, if there is one.
// A failed write leaves the copy in memory as it is: the next change
// writes again.
func (b *AddrBook) save(node string, rows []store.PeerAddr) {
	if b.st != nil {
		_ = b.st.SetPeerAddrs(context.Background(), node, rows)
	}
}

// Addrs is node's addresses in the order they are tried.
func (b *AddrBook) Addrs(node string) []string {
	var out []string
	for _, d := range b.Dial(node) {
		out = append(out, d.Addr)
	}
	return out
}

// Dial is node's addresses in the order they are tried, each with
// whether it ever completed a pinned handshake.
func (b *AddrBook) Dial(node string) []DialAddr {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.m[node]
	if e == nil {
		return nil
	}
	out := make([]DialAddr, 0, len(e.addrs))
	for _, a := range e.addrs {
		out = append(out, DialAddr{Addr: a.Addr, Good: a.Good})
	}
	return out
}

// Worked records that addr completed a pinned handshake with node: good,
// no failures, first.
func (b *AddrBook) Worked(node, addr string) {
	b.mu.Lock()
	e := b.m[node]
	if e == nil {
		b.mu.Unlock()
		return
	}
	i := slices.IndexFunc(e.addrs, func(a store.PeerAddr) bool { return a.Addr == addr })
	if i < 0 || i == 0 && e.addrs[0].Good && e.addrs[0].Fails == 0 {
		b.mu.Unlock()
		return
	}
	a := e.addrs[i]
	a.Good, a.Fails, a.Failed = true, 0, time.Time{}
	e.addrs = slices.Insert(slices.Delete(e.addrs, i, i+1), 0, a)
	rows := e.rows(node)
	b.mu.Unlock()
	b.save(node, rows)
}

// Failed records a failed attempt at addr (unreachable, a handshake
// failure, or a timeout): it goes after the addresses that do not fail,
// so the next attempt starts at the next one; after 24 hours of failing
// and at least 5 attempts it is dropped.
func (b *AddrBook) Failed(node, addr string, at time.Time) {
	b.mu.Lock()
	e := b.m[node]
	if e == nil {
		b.mu.Unlock()
		return
	}
	i := slices.IndexFunc(e.addrs, func(a store.PeerAddr) bool { return a.Addr == addr })
	if i < 0 {
		b.mu.Unlock()
		return
	}
	a := e.addrs[i]
	a.Fails++
	if a.Failed.IsZero() {
		a.Failed = at
	}
	e.addrs = slices.Delete(e.addrs, i, i+1)
	// An address that has aged out is kept while it is the peer's last and
	// the peer has a link URL a person gave: the peer's move to its link
	// rests on its pinned addresses having failed, and the link probes them
	// again until one answers.
	last := len(e.addrs) == 0 && b.hasGivenLink(node, e)
	if last || !(a.Fails >= addrDropFails && at.Sub(a.Failed) >= addrDropAfter) {
		e.addrs = append(e.addrs, a)
	}
	order(e.addrs)
	e.trim()
	rows := e.rows(node)
	b.mu.Unlock()
	b.save(node, rows)
}

// hasGivenLink reports whether a person gave node a link URL. The caller
// holds the lock.
func (b *AddrBook) hasGivenLink(node string, e *bookEntry) bool {
	if b.cfg[node] != "" {
		return true
	}
	return slices.ContainsFunc(e.links, func(l linkAddr) bool { return l.given })
}

// trim forgets which addresses were given once they are no longer kept.
func (e *bookEntry) trim() {
	for a := range e.given {
		if !slices.ContainsFunc(e.addrs, func(p store.PeerAddr) bool { return p.Addr == a }) {
			delete(e.given, a)
		}
	}
}

// peers lists, for a response, the nodes of members with addresses, most
// recently heard from first, at most MaxPeersListed; of each, only the
// addresses the asker would keep (Listed).
func (b *AddrBook) peers(members []string) []PullPeer {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []PullPeer
	var at []time.Time
	for _, n := range members {
		e := b.m[n]
		if e == nil {
			continue
		}
		p := PullPeer{Node: n}
		// The link URLs the node itself listed, held here, go on as the
		// node's word (one a person gave here does not: it is theirs); their
		// room is kept before the pinned addresses are capped.
		var links []string
		for _, l := range e.links {
			if l.self && !l.given {
				links = append(links, l.url)
			}
		}
		for _, a := range e.addrs {
			if RemoteAddrOK(a.Addr) && len(p.Addrs) < MaxAddrs-len(links) { // what the asker would keep (Listed)
				p.Addrs = append(p.Addrs, a.Addr)
			}
		}
		p.Addrs = append(p.Addrs, links...)
		if len(p.Addrs) == 0 {
			continue
		}
		if !e.seen.IsZero() {
			p.Seen = e.seen.UTC().Format(timeFormat)
		}
		out, at = append(out, p), append(at, e.seen)
	}
	idx := make([]int, len(out))
	for i := range idx {
		idx[i] = i
	}
	slices.SortStableFunc(idx, func(i, j int) int { return at[j].Compare(at[i]) })
	sorted := make([]PullPeer, 0, min(len(out), MaxPeersListed))
	for _, i := range idx {
		if len(sorted) == MaxPeersListed {
			break
		}
		sorted = append(sorted, out[i])
	}
	return sorted
}

// timeFormat is the time format of PROTOCOL section 0.
const timeFormat = "2006-01-02T15:04:05.000Z"

// ---- link URLs ----

// setLinks puts link URLs on e. given: a person gave them (an invite; at
// most MaxGivenLinks, extra ones are ignored). Otherwise another member
// listed them: they are held (at most MaxHeldLinks); its own word takes a
// slot before a third party's. replaceSelf (an advertisement heard from the
// node itself, whatever links it holds, even none) drops the links it
// listed before and does not list now. It reports whether the links a
// person gave changed, which are stored. The caller holds the lock.
func (e *bookEntry) setLinks(links []string, source string, seen time.Time, given, replaceSelf bool) (persist bool) {
	self := source == store.AddrSelf
	if replaceSelf && self && !given {
		e.links = slices.DeleteFunc(e.links, func(l linkAddr) bool {
			return l.self && !l.given && !slices.Contains(links, l.url)
		})
	}
	count := func(g bool) (n int) {
		for _, l := range e.links {
			if l.given == g {
				n++
			}
		}
		return n
	}
	for _, u := range links {
		if !core.ValidLinkURL(u) {
			continue
		}
		i := slices.IndexFunc(e.links, func(l linkAddr) bool { return l.url == u })
		switch {
		case given && i >= 0 && e.links[i].given:
			// already given
		case given && count(true) < MaxGivenLinks:
			if i >= 0 {
				e.links = slices.Delete(e.links, i, i+1) // held until now
			}
			e.links = slices.Insert(e.links, count(true), linkAddr{url: u, given: true, seen: seen})
			persist = true
		case given:
			// full: the person's earlier ones stand
		case i >= 0:
			e.links[i].self = e.links[i].self || self
			if seen.After(e.links[i].seen) {
				e.links[i].seen = seen
			}
		case count(false) < MaxHeldLinks:
			e.links = append(e.links, linkAddr{url: u, self: self, seen: seen})
		case self:
			// its own word pushes out the last third-party one
			for j := len(e.links) - 1; j >= 0; j-- {
				if !e.links[j].given && !e.links[j].self {
					e.links[j] = linkAddr{url: u, self: true, seen: seen}
					break
				}
			}
		}
	}
	return persist
}

// SetLinkPeers sets the link URLs from config.json link_peers, node id to
// URL, replacing the earlier set; they are a person's word and are
// dialled. It returns the node ids whose entry is not a node id or not a
// link URL, which it leaves out.
func (b *AddrBook) SetLinkPeers(peers map[string]string) (rejected []string) {
	cfg := map[string]string{}
	for n, u := range peers {
		if !core.ValidNode(n) || !core.ValidLinkURL(u) {
			rejected = append(rejected, n)
			continue
		}
		cfg[n] = u
	}
	slices.Sort(rejected)
	b.mu.Lock()
	b.cfg = cfg
	b.mu.Unlock()
	return rejected
}

// LinkURLs are node's link URLs that a person gave, in the order to try
// them: link_peers, then those of accepted invites. A link URL another
// member listed is never among them (OfferedLinks).
func (b *AddrBook) LinkURLs(node string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	if u := b.cfg[node]; u != "" {
		out = append(out, u)
	}
	if e := b.m[node]; e != nil {
		for _, l := range e.links {
			if l.given && !slices.Contains(out, l.url) {
				out = append(out, l.url)
			}
		}
	}
	return out
}

// canDial says whether this machine holds a way to dial node: a pinned
// (host:port) address, or a link URL a person gave. An address the dial
// rule refuses counts: it is tried, fails fast and is noted, and so ages
// out as a failing address does.
func (b *AddrBook) canDial(node string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cfg[node] != "" {
		return true
	}
	e := b.m[node]
	if e == nil {
		return false
	}
	if len(e.addrs) > 0 {
		return true
	}
	for _, l := range e.links {
		if l.given {
			return true
		}
	}
	return false
}

// OfferedLinks are the link URLs other members listed for node that are
// held and not dialled, for status and net check: "offered by the member,
// not dialled; add it to link_peers to use it". One a person gave is not
// among them.
func (b *AddrBook) OfferedLinks(node string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.m[node]
	if e == nil {
		return nil
	}
	var out []string
	for _, l := range e.links {
		if !l.given && b.cfg[node] != l.url {
			out = append(out, l.url)
		}
	}
	return out
}

// PinnedFailing is LinkBook's: see there.
func (b *AddrBook) PinnedFailing(node string) (since time.Time, failing bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.m[node]
	if e == nil {
		return time.Time{}, false
	}
	n := 0
	for _, a := range e.addrs {
		if _, why := b.rule(node, a.Addr); why != "" {
			continue // held, never dialled, so it never fails
		}
		if b.proxySkips(node, a.Addr) {
			continue // skipped under the proxy: never dialled, never a failure
		}
		if a.Fails == 0 {
			return time.Time{}, false
		}
		n++
		if !a.Failed.IsZero() && (since.IsZero() || a.Failed.Before(since)) {
			since = a.Failed
		}
	}
	return since, n > 0
}
