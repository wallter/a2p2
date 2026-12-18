package node

import (
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

func (b *AddrBook) Addrs(node string) []string {
	var out []string
	for _, d := range b.Dial(node) {
		out = append(out, d.Addr)
	}
	return out
}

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

func (b *AddrBook) Worked(node, addr string) {
	b.mu.Lock()
	e := b.m[node]
	if e == nil {
		b.mu.Unlock()
		return
	}
	i := slices.IndexFunc(e.addrs, func(a store.PeerAddr) bool { return a.Addr == addr })
	if i >= 0 {
		e.addrs[i].MismatchKind, e.addrs[i].MismatchIssuer, e.addrs[i].MismatchAt = "", "", time.Time{}
	}
	if i < 0 || i == 0 && e.addrs[0].Good && e.addrs[0].Fails == 0 {
		b.mu.Unlock()
		return
	}
	a := e.addrs[i]
	a.Good, a.Fails, a.Failed = true, 0, time.Time{}
	e.addrs = slices.Insert(slices.Delete(e.addrs, i, i+1), 0, a)
	b.mu.Unlock()
	b.save(node)
}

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
	if len(e.addrs) == 0 || !(a.Fails >= addrDropFails && at.Sub(a.Failed) >= addrDropAfter) {
		e.addrs = append(e.addrs, a)
	}
	order(e.addrs)
	e.trim()
	b.mu.Unlock()
	b.save(node)
}

func (e *bookEntry) trim() {
	for a := range e.given {
		if !slices.ContainsFunc(e.addrs, func(p store.PeerAddr) bool { return p.Addr == a }) {
			delete(e.given, a)
		}
	}
}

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
		for _, a := range e.addrs {
			if RemoteAddrOK(a.Addr) && len(p.Addrs) < MaxAddrs {
				p.Addrs = append(p.Addrs, a.Addr)
			}
		}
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
