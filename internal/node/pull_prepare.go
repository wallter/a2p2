package node

// Preparing one request (PROTOCOL 4.1): its seen, detail, log entries and the offer of records the peer lacks.

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// An offer based on a stale stream position may arrive before its
// predecessors. Keep the ID and the peer's original position until the
// next observation of that stream.
type offeredRecord struct {
	stream streamKey
	before int64
	id     string
}

// prepared is one request and what it was built from.
type prepared struct {
	req      *PullRequest
	own      summary
	old      map[string]store.Observation
	at       time.Time       // when it was built: the date of what its response tells
	order    int64           // and its count among observations (Exchange.next)
	base     int             // its size without entries and offer
	heads    []string        // the peer's log heads it was built against (nil: not known)
	offered  map[string]bool // authors of the records offered
	fresh    int             // records offered for the first time in this run
	offerCut bool
	probe    bool // first contact: ask for heads before sending entries
	logCut   bool
	relog    bool // only reads the rest of the log of a peer removed here (prepare)
}

// prepare builds an opening request (with seen on the first request if still
// valid) or a continuing one with detail for chunk and snap; with an offer
// if o.Offer is set (built against base, the peer's summary as observed when
// the round began, less what sent holds: one offer for the round, sent in
// pages); and with the log entries not at or before peerLog (the peer's
// heads; nil: as last observed), evidence the peer could hold unlisted at
// most once in the exchange; or after a refusal as refused says (the
// accepted log from the start, then nothing; never an offer); all within
// the request limit: detail first, then entries, then the offer. With
// relog, the peer's last answer removed it here and said its log has more
// (round): the request goes to it although it is not a member and only
// reads the rest of its log. It is an opening with the sum of an empty
// summary and this machine's log heads and extra: no seen, addresses,
// peers, entries, detail or offer, so the removed peer learns nothing
// more of this machine.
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
	err := r.m.viewLazy(ctx, room, func(v *roomView) error { // loaded by summarize or buildPage if they need it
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
		q := &PullRequest{V: PullVersion, Room: room, Log: PullLog{Heads: heads, Extra: extra}}
		if p.relog {
			q.Sum = sumOf(nil)
			p.req, p.base = q, jsonSize(q)
			return nil
		}
		if snap == "" {
			q.Sum = own.sum()
			if s, ok := x.seenOf(key, gen); first && ok && s.own == q.Sum {
				q.Seen = s.server
			}
			q.Addrs = x.addrs
			if len(q.Addrs) > MaxAddrs {
				q.Addrs = q.Addrs[:MaxAddrs]
			}
			q.Peers = x.wantPeers(rl, peer, p.at)
		} else {
			q.Snap, q.Detail = snap, map[string][]store.StreamDetail{}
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
			// Refused even the whole log: none until something changes.
		case pl == nil && o.headsFirst && first && !offering && len(extra) == 0 && len(heads) < MaxLogHeads:
			// Equal heads cover every accepted entry only when our list
			// is complete. Held and refused entries need their own exchange.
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
				want := map[string][]store.StreamDetail{}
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

// offerable says whether an offer built against detail, the peer's detail
// as learned in a round, would carry a record not in sent.
func (x *Exchange) offerable(ctx context.Context, room, peer string, gen int64, detail map[string][]store.StreamDetail,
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

// ownSummary is this machine's summary of room now.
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
