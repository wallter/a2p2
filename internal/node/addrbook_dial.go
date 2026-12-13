package node

// Dialling: Addrs and Dial, the results Worked and Failed note, and
// the peers listed in a response.

import (
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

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
