package node

// Link URLs: setLinks, SetLinkPeers, LinkURLs and OfferedLinks, and
// what they make dialable (canDial, PinnedFailing).

import (
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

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
