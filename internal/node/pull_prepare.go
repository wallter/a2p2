package node

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

type offeredRecord struct {
	stream streamKey
	before int64
	id     string
}

type prepared struct {
	req      *wire.PullRequest
	own      summary
	old      map[string]store.Observation
	at       time.Time
	order    int64
	base     int
	heads    []string
	offered  map[string]bool
	fresh    int
	offerCut bool
	probe    bool
	logCut   bool
	relog    bool
}

func (x *Exchange) prepare(ctx context.Context, room, peer string, gen int64, chunk []string, snap string, first bool,
	o PullOpts, base map[string]store.Observation, run *carried, peerLog *store.PeerLog, relog bool) (prepared, error) {
	r := x.r
	var p prepared
	sent := run.sent
	r.mu.Lock()
	defer r.mu.Unlock()
	rl := r.rooms[room]
	if rl == nil || rl.gen != gen {
		return p, ErrStaleGeneration
	}
	st := rl.st
	if !slices.Contains(st.Members, peer) {
		if !relog {
			return p, ErrPeerNotMember
		}
		p.relog = true
	}
	heads, extra := rl.logHeads()
	p.at, p.order = r.m.now(), x.next()
	key := [2]string{room, peer}
	err := r.m.viewLazy(ctx, room, func(v *roomView) error {
		own, err := r.summarize(v, st)
		if err != nil {
			return err
		}
		p.own = own
		obs, err := v.rd.Observed(room, peer)
		if err != nil {
			return err
		}
		var oldLog *store.PeerLog
		p.old, oldLog = observedMap(obs)
		q := &wire.PullRequest{V: wire.PullVersion, Room: room, Log: wire.PullLog{Heads: heads, Extra: extra}}
		if p.relog {
			q.Sum = wire.Sum(nil)
			p.req, p.base = q, jsonSize(q)
			return nil
		}
		if snap == "" {
			q.Sum = own.sum()
			if s, ok := x.seenOf(key, gen); first && ok && s.own == q.Sum {
				q.Seen = s.server
			}
			q.Addrs = x.addrs()
			if len(q.Addrs) > wire.MaxAddrs {
				q.Addrs = q.Addrs[:wire.MaxAddrs]
			}
			q.Peers = x.wantPeers(rl, peer, p.at)
		} else {
			q.Snap, q.Detail = snap, map[string][]wire.StreamDetail{}
			for _, a := range chunk {
				q.Detail[a] = own.detailOf(a)
			}
		}
		p.base = jsonSize(q)
		budget := maxRequestBytes - p.base - wireMargin
		if base == nil {
			base = p.old
			run.retryAfterRestore(base)
		}
		rf := x.refusalOf(key, heads)
		offering := o.Offer && len(base) > 0 && rf == nil
		entryBudget := budget
		if offering {
			entryBudget = budget / 2
		}
		pl := peerLog
		if pl == nil {
			pl = oldLog
		}
		once := func(id string, unlisted bool) bool { return !unlisted || !sent["x:"+id] }
		var unlisted []string
		switch {
		case rf != nil && rf.full:
			q.Log.Entries, p.logCut, _ = rl.entriesFor(nil, nil, false, budget, acceptedOnly)
		case rf != nil:

		case pl == nil && o.headsFirst && first && !offering && len(extra) == 0 && len(heads) < wire.MaxLogHeads:

			p.probe = true
		case pl == nil:
			q.Log.Entries, p.logCut, unlisted = rl.entriesFor(nil, nil, false, entryBudget, once)
		default:
			p.heads = pl.Heads
			q.Log.Entries, p.logCut, unlisted = rl.entriesFor(pl.Heads, pl.Extra, true, entryBudget, once)
		}
		for _, id := range unlisted {
			sent["x:"+id] = true
		}
		budget -= wiresSize(q.Log.Entries)
		if offering {
			if perm, ok := st.Permissions[peer]; ok {
				want := map[string][]wire.StreamDetail{}
				var authors []string
				for _, a := range sortedIDs(base) {
					if d := base[a].Detail; d != nil && slices.Contains(st.Admitted, a) {
						want[a], authors = d, append(authors, a)
					}
				}
				limit := x.offerLimit
				if o.OfferLimit > 0 && o.OfferLimit < limit {
					limit = o.OfferLimit
				}
				items, cut, err := x.buildPage(v, readableBy(v, perm), want, authors, sent, nil, limit, budget)
				if err != nil {
					return err
				}
				p.offered = map[string]bool{}
				for _, it := range items {
					q.Offer = append(q.Offer, json.RawMessage(it.wire()))
					if _, retry := sent[it.r.id]; !retry {
						p.fresh++
						k := it.r.stream()
						if c := detailC(want[k.author], k.epoch); c > 0 && it.r.f.Seq > c {
							run.pending = append(run.pending, offeredRecord{k, c, it.r.id})
						}
					}
					sent[it.r.id] = true
					p.offered[it.r.author] = true
				}
				q.OfferMore, p.offerCut = cut && len(items) > 0, cut
			}
		}
		p.req = q
		return nil
	})
	return p, err
}

func (x *Exchange) offerable(ctx context.Context, room, peer string, gen int64, detail map[string][]wire.StreamDetail,
	sent map[string]bool) (bool, error) {
	r := x.r
	r.mu.Lock()
	defer r.mu.Unlock()
	rl := r.rooms[room]
	if rl == nil || rl.gen != gen {
		return false, ErrStaleGeneration
	}
	perm, ok := rl.st.Permissions[peer]
	if !ok {
		return false, nil
	}
	var authors []string
	for _, a := range sortedIDs(detail) {
		if slices.Contains(rl.st.Admitted, a) {
			authors = append(authors, a)
		}
	}
	found := false
	err := r.m.view(ctx, room, func(v *roomView) error {
		items, _, err := x.buildPage(v, readableBy(v, perm), detail, authors, sent, nil, 1, maxRequestBytes)
		found = len(items) > 0
		return err
	})
	return found, err
}

func (x *Exchange) ownSummary(ctx context.Context, room string, gen int64) (summary, error) {
	r := x.r
	r.mu.Lock()
	defer r.mu.Unlock()
	rl := r.rooms[room]
	if rl == nil || rl.gen != gen {
		return summary{}, ErrStaleGeneration
	}
	var own summary
	err := r.m.viewLazy(ctx, room, func(v *roomView) (err error) {
		own, err = r.summarize(v, rl.st)
		return err
	})
	return own, err
}
