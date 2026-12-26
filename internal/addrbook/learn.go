package addrbook

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func LoadBook(ctx context.Context, st *store.Store) (*Book, error) {
	rows, err := st.PeerAddrs(ctx)
	if err != nil {
		return nil, err
	}
	b := NewBook()
	b.st = st
	for _, a := range rows {
		e := b.m[a.Node]
		if e == nil {
			e = &bookEntry{}
			b.m[a.Node] = e
		}
		if !core.ValidAddr(a.Addr) {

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

func (b *Book) Keep(member func(node string) bool) {
	b.SaveRemoved(b.RemoveNonmembers(member))
}

func (b *Book) RemoveNonmembers(member func(string) bool) []string {
	b.mu.Lock()
	var gone []string
	for n := range b.m {
		if !member(n) {
			delete(b.m, n)
			gone = append(gone, n)
		}
	}
	maps.DeleteFunc(b.otherVersion, func(n string, _ bool) bool { return !member(n) })
	b.mu.Unlock()
	return gone
}

func (b *Book) SaveRemoved(gone []string) {
	for _, n := range gone {
		b.Save(n)
	}
}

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

func (b *Book) LearnJoin(j store.Join) {
	if b != nil && j.Admin != "" && len(j.Addrs) != 0 {
		b.Learn(j.Admin, j.Addrs, time.Time{})
	}
}

func (b *Book) Learn(node string, addrs []string, seen time.Time) {
	b.add(node, addrs, store.AddrPeer, seen, true, false)
}

func (b *Book) Replace(node string, addrs []string, seen time.Time) {
	b.add(node, addrs, store.AddrSelf, seen, true, false)
}

func (b *Book) Heard(node string, addrs []string, seen time.Time) {
	if len(addrs) == 0 {
		return
	}
	b.add(node, remoteAddrs(addrs), store.AddrSelf, seen, false, true)
}

func (b *Book) Listed(node string, addrs []string, seen time.Time) {
	b.add(node, remoteAddrs(addrs), store.AddrPeer, seen, false, false)
}

func remoteAddrs(addrs []string) []string {
	var out []string
	for _, a := range addrs {
		if RemoteAddrOK(a) {
			out = append(out, a)
		}
	}
	return out
}

func (b *Book) Rule(node, addr string) (given bool, refused string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.rule(node, addr)
}

func (b *Book) rule(node, addr string) (bool, string) {
	if e := b.m[node]; e != nil && e.given[addr] {
		return true, ""
	}
	return false, Refusal(addr)
}

type HeldAddr struct {
	Addr string `json:"addr"`
	Why  string `json:"why"`
}

func (b *Book) Held(node string) []HeldAddr {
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

func (b *Book) add(node string, addrs []string, source string, seen time.Time, given, empty bool) {
	if b.remember(node, addrs, source, seen, given, empty) {
		b.Save(node)
	}
}

// LearnUnsaved is Learn without the write, for a caller that holds a lock of its own. It says whether Save is owed.
func (b *Book) LearnUnsaved(node string, addrs []string) bool {
	return b.remember(node, addrs, store.AddrPeer, time.Time{}, true, false)
}

func (b *Book) remember(node string, addrs []string, source string, seen time.Time, given, empty bool) bool {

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

		e.addrs = slices.DeleteFunc(e.addrs, func(a store.PeerAddr) bool {
			return a.Source == store.AddrSelf && !slices.Contains(addrs, a.Addr)
		})
	}
	for _, a := range addrs {
		if a == "" || len(a) > wire.MaxAddrBytes {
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
		if len(e.addrs) < wire.MaxAddrs {
			e.addrs = append(e.addrs, pa)
			continue
		}
		if source != store.AddrSelf && !given {
			continue
		}

		for i := len(e.addrs) - 1; i >= 0; i-- {
			if e.addrs[i].Source != store.AddrSelf || given && e.addrs[i].Fails > 0 {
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

func (b *Book) evict() {
	var oldest string
	for n, e := range b.m {
		if oldest == "" || e.seen.Before(b.m[oldest].seen) {
			oldest = n
		}
	}
	delete(b.m, oldest)
}

// Save writes what the book holds of node to the store.
func (b *Book) Save(node string) {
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
