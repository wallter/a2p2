package node

// Learning addresses: what is kept and what is dropped, the rules of
// Learn, Replace, Heard and Listed, and Held's account of the rest.

import (
	"context"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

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
		if !core.ValidAddr(a.Addr) {
			// Not an address any more (an older version stored link URLs
			// here); nothing reads them.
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
	b.saveRemoved(b.removeNonmembers(member))
}

// removeNonmembers changes memory only, so the scheduler can use
// the current membership without holding Rooms.mu during disk writes.
func (b *AddrBook) removeNonmembers(member func(string) bool) []string {
	b.mu.Lock()
	var gone []string
	for n := range b.m {
		if !member(n) {
			delete(b.m, n)
			gone = append(gone, n)
		}
	}
	b.mu.Unlock()
	return gone
}

func (b *AddrBook) saveRemoved(gone []string) {
	for _, n := range gone {
		b.save(n)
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

// learnJoin uses only the addresses recorded with the approved preview.
func (b *AddrBook) learnJoin(j store.Join) {
	if b != nil && j.Admin != "" && len(j.Addrs) != 0 {
		b.Learn(j.Admin, j.Addrs, time.Time{})
	}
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

// remoteAddrs keeps the addresses RemoteAddrOK accepts.
func remoteAddrs(addrs []string) []string {
	var out []string
	for _, a := range addrs {
		if RemoteAddrOK(a) {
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
		}
	}
	return out
}

// add puts addrs for node from source; given marks them as this
// machine's person's. empty: an empty addrs still replaces node's own.
func (b *AddrBook) add(node string, addrs []string, source string, seen time.Time, given, empty bool) {
	if b.remember(node, addrs, source, seen, given, empty) {
		b.save(node)
	}
}

// remember updates memory only. The caller persists a changed entry after
// releasing any room lock.
func (b *AddrBook) remember(node string, addrs []string, source string, seen time.Time, given, empty bool) bool {
	// Only host:port is dialled: a link URL a saved join still holds from
	// before D114 must not take one of a peer's places.
	addrs = slices.DeleteFunc(slices.Clone(addrs), func(a string) bool { return !core.ValidAddr(a) })
	if len(addrs) == 0 && !empty {
		return false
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
	changed := !slices.EqualFunc(before, e.addrs, func(x, y store.PeerAddr) bool {
		return x.Addr == y.Addr && x.Source == y.Source
	})
	b.mu.Unlock()
	return changed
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

// Serialize snapshots with their writes. A delayed removal must save
// any replacement learned in the meantime, never delete it. As before,
// a failed write leaves memory intact and the next change writes again.
func (b *AddrBook) save(node string) {
	if b.st == nil {
		return
	}
	b.saveMu.Lock()
	defer b.saveMu.Unlock()
	b.mu.Lock()
	var rows []store.PeerAddr
	if e := b.m[node]; e != nil {
		rows = slices.Clone(e.addrs)
	}
	b.mu.Unlock()
	_ = b.st.SetPeerAddrs(context.Background(), node, rows)
}
