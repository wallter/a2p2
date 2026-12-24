package node

import (
	"context"
	"net/netip"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

func (r *Rooms) memberOf(room, peer string) (held, member bool) {
	st, err := r.State(room)
	if err != nil {
		return false, false
	}
	return true, slices.Contains(st.Members, peer)
}

type sourceKey struct{}

func WithSource(ctx context.Context, remoteAddr string) context.Context {
	return context.WithValue(ctx, sourceKey{}, remoteAddr)
}

func sourceGroup(ctx context.Context) string {
	s, _ := ctx.Value(sourceKey{}).(string)
	ap, err := netip.ParseAddrPort(s)
	if err != nil {
		return ""
	}
	ip := ap.Addr().Unmap()
	if ip.Is6() {
		p, _ := ip.Prefix(64)
		return p.String()
	}
	return ip.String()
}

const (
	strangerEntriesBurst    = 4 * MaxLogEntries
	strangerEntriesEvery    = time.Second / 32
	strangerEntriesInFlight = 2
	strangerSourceBurst     = 2 * MaxLogEntries
	strangerSourceEvery     = time.Second / 8
	maxStrangerSources      = 1024

	strangerMinCost = 8
)

func (x *Exchange) strangerEntries(source string, n int) (done func(), wait time.Duration) {
	cost := float64(min(max(n, strangerMinCost), MaxLogEntries))
	now := x.r.m.now()
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.strangerBusy >= strangerEntriesInFlight {

		w := max(time.Duration(cost)*strangerEntriesEvery,
			x.strangers.waitN(now, cost, strangerEntriesBurst, strangerEntriesEvery))
		if src := x.strangerBy[source]; src != nil {
			w = max(w, src.waitN(now, cost, strangerSourceBurst, strangerSourceEvery))
		}
		return nil, w
	}
	src := x.strangerBy[source]
	if src == nil {
		if len(x.strangerBy) >= maxStrangerSources {
			for k, t := range x.strangerBy {
				if t.full(now, strangerSourceBurst, strangerSourceEvery) {
					delete(x.strangerBy, k)
				}
			}
		}
		if len(x.strangerBy) >= maxStrangerSources {
			source = ""
		}
		if src = x.strangerBy[source]; src == nil {
			src = &tokens{}
			x.strangerBy[source] = src
		}
	}
	if w := max(src.waitN(now, cost, strangerSourceBurst, strangerSourceEvery),
		x.strangers.waitN(now, cost, strangerEntriesBurst, strangerEntriesEvery)); w > 0 {
		return nil, w
	}
	src.takeN(now, cost, strangerSourceBurst, strangerSourceEvery)
	x.strangers.takeN(now, cost, strangerEntriesBurst, strangerEntriesEvery)
	x.strangerBusy++
	return func() {
		x.mu.Lock()
		x.strangerBusy--
		x.mu.Unlock()
	}, 0
}

func (x *Exchange) forget(room, peer string) {
	key := [2]string{room, peer}
	x.mu.Lock()
	defer x.mu.Unlock()
	delete(x.heard, key)
	delete(x.evidence, key)
	delete(x.pages, key)
	delete(x.known, key)
}

const ReachedFor = time.Hour

func (x *Exchange) exchanged(room, peer string) {
	now := x.r.m.now()
	x.mu.Lock()
	defer x.mu.Unlock()
	x.lastEx[[2]string{room, peer}] = now
}

func (x *Exchange) exchangedIn(room string) map[string]time.Time {
	x.mu.Lock()
	defer x.mu.Unlock()
	out := map[string]time.Time{}
	for k, at := range x.lastEx {
		if k[0] == room {
			out[k[1]] = at
		}
	}
	return out
}

func (r *Rooms) OnlyReached(room, node string) bool {
	if r.reached == nil {
		return false
	}
	st, err := r.State(room)
	if err != nil || !slices.Contains(st.Members, node) {
		return false
	}
	now := r.m.now()
	var recent []string
	for p, at := range r.reached(room) {
		if p != r.m.ID && slices.Contains(st.Members, p) && now.Sub(at) < ReachedFor && !at.After(now) {
			recent = append(recent, p)
		}
	}
	return len(recent) == 1 && recent[0] == node
}

const tidyEvery = 10 * time.Minute

func pruneKeys[K comparable, V any](m map[K]V, keep func(K) bool) {
	for k := range m {
		if !keep(k) {
			delete(m, k)
		}
	}
}

func (x *Exchange) tidy(ctx context.Context) {
	r := x.r
	r.mu.Lock()
	members := map[string][]string{}
	gens := map[string]int64{}
	for id, rl := range r.rooms {
		members[id], gens[id] = slices.Clone(rl.st.Members), rl.gen
	}
	r.mu.Unlock()
	keep := func(k [2]string) bool {
		ms, held := members[k[0]]
		return held && slices.Contains(ms, k[1])
	}
	keepRoom := func(k [2]string) bool {
		_, held := members[k[0]]
		return held
	}
	x.mu.Lock()
	pruneKeys(x.heard, keep)
	pruneKeys(x.evidence, keep)
	pruneKeys(x.pages, keep)
	pruneKeys(x.known, keep)
	pruneKeys(x.refused, keep)
	pruneKeys(x.seen, keep)
	pruneKeys(x.resume, keep)
	pruneKeys(x.carries, keep)
	pruneKeys(x.asked, keep)
	pruneKeys(x.lastEx, keep)
	pruneKeys(x.latest, keepRoom)
	x.mu.Unlock()
	now := r.m.now()
	for _, room := range sortedIDs(members) {

		r.mu.Lock()
		rl := r.rooms[room]
		if rl != nil && rl.gen == gens[room] {
			_, _ = r.m.st.Exchange(ctx, room, rl.gen, func(tx *store.Tx) error {
				return tx.DropReports(room, rl.st.Members, now.Add(-hintLife))
			})
		}
		r.mu.Unlock()
	}
}

const hintLife = 24 * time.Hour
