package node

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

type placed struct {
	stored, repaired int
	blocked          map[streamKey]bool
	tooManyHeads     bool
	authors          map[string]bool
	carriers         []store.SecretCarrier
}

func (r *Rooms) place(tx *store.Tx, rl *roomLog, st members.State, look func(string) *core.VerifiedEntry,
	keys core.Keys, recs []checkedRecord, refused *int, now time.Time) (placed, error) {
	sp, err := tx.Savepoint()
	if err != nil {
		return placed{}, err
	}
	before := *refused
	p, err := r.placeEach(tx, rl, st, look, keys, recs, refused, now)
	if err != nil || !p.tooManyHeads {
		return p, errors.Join(err, sp.Release())
	}
	for _, deferred := range []bool{true, false} {
		if err := sp.Rollback(); err != nil {
			return p, err
		}
		if sp, err = tx.Savepoint(); err != nil {
			return p, err
		}
		*refused = before
		tx.DeferHeads(deferred)
		p, err = r.placeEach(tx, rl, st, look, keys, recs, refused, now)
		tx.DeferHeads(false)
		if err != nil {
			return p, errors.Join(err, sp.Release())
		}
		if !deferred {
			break
		}
		over, err := tx.OverHeads(rl.id, sortedIDs(p.authors))
		if err != nil || !over {
			return p, errors.Join(err, sp.Release())
		}
	}
	return p, sp.Release()
}

func (r *Rooms) placeEach(tx *store.Tx, rl *roomLog, st members.State, look func(string) *core.VerifiedEntry,
	keys core.Keys, recs []checkedRecord, refused *int, now time.Time) (placed, error) {
	p := placed{blocked: map[streamKey]bool{}, authors: map[string]bool{}}
	for _, c := range recs {
		rec := c.rec
		if rec == nil {
			*refused++
			continue
		}
		a := rec.Author()
		k := streamKey{a, rec.Fields().Epoch}
		if rec.Fields().Room != rl.id {
			*refused++
			continue
		}
		if a != r.m.ID && !slices.Contains(st.Admitted, a) {
			*refused++
			continue
		}
		v, ok := c.verified(keys)
		if !ok {
			*refused++
			p.blocked[k] = true
			continue
		}
		out, err := tx.PutRecordPlanned(v, 0, r.recordPlan(st, look, v, now))
		if err != nil {
			return p, err
		}
		switch out {
		case store.OutcomeStored:
			p.stored++
			p.authors[a] = true
			p.carriers = secretCarrierOf(p.carriers, rec)
		case store.OutcomeRepaired:
			p.repaired++
			p.carriers = secretCarrierOf(p.carriers, rec)
		case store.OutcomeHeld:
		case store.OutcomeTooManyHeads:
			p.tooManyHeads = true
			*refused++
			p.blocked[k] = true
		default:
			*refused++
			p.blocked[k] = true
		}
	}
	return p, nil
}

func secretCarrierOf(cs []store.SecretCarrier, rec *core.Record) []store.SecretCarrier {
	f := rec.Fields()
	if f.Secret == "" || f.Kind != core.KindMessage {
		return cs
	}
	return append(cs, store.SecretCarrier{Msg: rec.ID(), Author: rec.Author(), ID: f.Secret, Created: f.Created})
}

func refusalCodeOr(err error, def string) string {
	if c := core.RefusalCode(err); c != "" {
		return c
	}
	return def
}

func openingRows(resp *wire.PullResponse, own summary, old map[string]store.Observation) []store.Observation {
	rows := make([]store.Observation, len(resp.Authors))
	for i, a := range resp.Authors {
		d := resp.Digests[a]
		rows[i] = store.Observation{Author: a, Digest: d}
		switch {
		case d == "":
			rows[i].Detail = []wire.StreamDetail{}
		case own.digests[a] == d:
			rows[i].Detail = own.detail[a]
		case old[a].Digest == d:
			rows[i].Detail = old[a].Detail
		}
	}
	return rows
}

func detailRows(detail map[string][]wire.StreamDetail) []store.Observation {
	var out []store.Observation
	for _, a := range sortedIDs(detail) {
		o := store.Observation{Author: a, Detail: detail[a]}
		if len(o.Detail) > 0 {
			o.Digest = wire.Digest(o.Detail)
		} else {
			o.Detail = []wire.StreamDetail{}
		}
		out = append(out, o)
	}
	return out
}

func observedMap(obs []store.Observation) (map[string]store.Observation, *store.PeerLog) {
	m := map[string]store.Observation{}
	var log *store.PeerLog
	for _, o := range obs {
		if o.Author == "" {
			log = o.Log
			continue
		}
		m[o.Author] = o
	}
	return m, log
}

func (x *Exchange) next() int64 {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.made++
	return x.made
}

func (x *Exchange) later(room, peer string, n int64) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return n > x.latest[[2]string{room, peer}]
}

func (x *Exchange) stored(room, peer string, n int64) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if k := [2]string{room, peer}; n > x.latest[k] {
		x.latest[k] = n
	}
}

func observe(tx *store.Tx, room, peer string, st members.State, rows []store.Observation, log store.PeerLog, at time.Time,
	whole bool) error {
	all := append(slices.Clone(rows), store.Observation{Author: "", Log: &log})
	write := tx.ObservePart
	if whole {
		write = tx.Observe
	}
	if err := write(room, peer, at, all); err != nil {
		return err
	}
	for _, o := range rows {
		if !slices.Contains(st.Admitted, o.Author) || o.Detail == nil {
			continue
		}
		known := map[string]int64{}
		for _, s := range o.Detail {
			known[s.E] = s.C
		}
		if err := tx.NoteKnown(room, peer, o.Author, known, at); err != nil {
			return err
		}
	}
	return nil
}

func checkResponse(resp *wire.PullResponse, q *wire.PullRequest, maxResponseBytes int) error {
	bad := func(what string) error { return fmt.Errorf("pull: bad response: %s", what) }
	if resp == nil || resp.V != wire.PullVersion {
		return bad("v")
	}
	switch {
	case len(resp.Log.Entries) > wire.MaxLogEntries || len(resp.Log.Heads) > wire.MaxLogHeads || len(resp.Log.Extra) > wire.MaxLogExtra ||
		!wire.UniqueIDs(resp.Log.Heads) || !wire.UniqueIDs(resp.Log.Extra):
		return bad("log")
	case len(resp.Page) > wire.MaxPageRecords:
		return bad("page")
	case len(resp.Log.Heads) == 0:
		return bad("log heads")
	case len(resp.Peers) > wire.MaxPeersListed, resp.Peers != nil && !q.Peers:
		return bad("peers")
	case !checkWants(resp.Want):
		return bad("want")
	}
	for _, p := range resp.Peers {
		if !validPeer(p) {
			return bad("peer")
		}
	}
	if q.Sum != "" {
		switch {
		case resp.Pushed():
			if !q.Push || !resp.GoodPush() {
				return bad("push")
			}
			return checkSize(resp, bad, maxResponseBytes)
		case resp.Detail != nil || resp.Page != nil || resp.More:
			return bad("page or detail to an opening")
		case resp.Same && (resp.Authors != nil || resp.Digests != nil || resp.Sum != "" ||
			len(resp.Log.Entries) > 0 || resp.Log.More):
			return bad("same with more than the log heads")
		case resp.Same:
			return checkSize(resp, bad, maxResponseBytes)
		case len(resp.Authors) < 1 || len(resp.Authors) > wire.MaxPullAuthors:
			return bad("authors")
		}
		authors := make(map[string]bool, len(resp.Authors))
		for _, a := range resp.Authors {
			if !core.ValidNode(a) || authors[a] {
				return bad("authors")
			}
			authors[a] = true
		}
		for a, d := range resp.Digests {
			if !authors[a] || len(d) != core.HashHexLen || !core.IsLowerHex(d) {
				return bad("digests")
			}
		}
		if resp.Sum != wire.Sum(resp.Digests) {
			return bad("sum")
		}
		return checkSize(resp, bad, maxResponseBytes)
	}
	if resp.Same || resp.Authors != nil || resp.Digests != nil || resp.Sum != "" {
		return bad("detail form")
	}

	asked, got := sortedIDs(q.Detail), sortedIDs(resp.Detail)
	if len(got) > len(asked) || !slices.Equal(got, asked[:len(got)]) {
		return bad("detail")
	}
	for _, d := range resp.Detail {
		if d == nil || wire.CheckDetail(d) != nil {
			return bad("detail")
		}
	}
	for _, r := range pageRecords(resp) {
		if r.rec != nil {
			if _, ok := resp.Detail[r.rec.Author()]; !ok {
				return bad("page record of an author not in the detail")
			}
		}
	}
	return checkSize(resp, bad, maxResponseBytes)
}

func checkSize(resp *wire.PullResponse, bad func(string) error, maxResponseBytes int) error {
	if jsonSize(resp) > maxResponseBytes {
		return bad("size")
	}
	return nil
}

type appliedResp struct {
	entries          bool
	stored, repaired int
	blocked          map[streamKey]bool
	refused          int
	carriers         []store.SecretCarrier
	gone             bool
	closed           bool // a push left this machine with what the peer holds
	observed         bool
}

var errPeerGone = errors.New("pull: the answering peer is not a member here")

func (x *Exchange) apply(ctx context.Context, room, peer string, gen int64, p prepared, resp *wire.PullResponse) (appliedResp, error) {
	r := x.r
	checked, err := x.check(ctx, room, peer, resp.Log.Entries, func() []checkedRecord { return pageRecords(resp) })
	if errors.Is(err, ErrNoRoom) {
		return appliedResp{}, ErrStaleGeneration
	}
	if err != nil {
		return appliedResp{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	rl := r.rooms[room]
	if rl == nil || rl.gen != gen {
		return appliedResp{}, ErrStaleGeneration
	}
	now := r.m.now()
	if resp.Pushed() { // it says what the peer holds now, not when the wait began
		p.order = x.next()
	}
	var a appliedResp
	refused := 0

	wasMember := slices.Contains(rl.st.Members, peer)
	commit := func(ctx context.Context, b *store.LogBatch, st members.State, look func(string) *core.VerifiedEntry, keys core.Keys) (int64, error) {
		if !wasMember && !slices.Contains(st.Members, peer) {
			return 0, errPeerGone
		}
		a = appliedResp{entries: b != nil}
		var n int64
		_, err := r.m.st.Exchange(ctx, room, gen, func(tx *store.Tx) error {
			if b != nil {
				var err error
				if n, err = tx.ApplyLog(*b); err != nil {
					return err
				}
			}
			if !slices.Contains(st.Members, peer) {
				a.gone = true
				return nil
			}
			pl, err := r.place(tx, rl, st, look, keys, checked.records(), &refused, now)
			if err != nil {
				return err
			}
			a.stored, a.repaired, a.blocked, a.carriers = pl.stored, pl.repaired, pl.blocked, pl.carriers
			plog := store.PeerLog{Heads: resp.Log.Heads, Extra: resp.Log.Extra}
			a.observed = x.later(room, peer, p.order)
			var own summary
			if resp.Pushed() {
				if own, err = r.summarize(r.m.newView(tx.Reader(), room, now), st); err != nil {
					return err
				}
				a.closed = own.sum() == resp.Sum
			}
			switch {
			case !a.observed:
			case a.closed: // dated now: the request is as old as the wait, older than what it brought
				err = observe(tx, room, peer, st, own.rows(), plog, now, true)
			case resp.Pushed():
				err = tx.ObserveLog(room, peer, now, plog)
			case resp.Same && (p.req.Seen == "" || p.req.Seen == p.req.Sum):
				err = observe(tx, room, peer, st, p.own.rows(), plog, p.at, true)
			case resp.Same:
				err = tx.ObserveLog(room, peer, p.at, plog)
			case p.req.Sum != "":
				var old []store.Observation
				if old, err = tx.Reader().Observed(room, peer); err == nil {
					om, _ := observedMap(old)
					rows := openingRows(resp, p.own, om)
					err = observe(tx, room, peer, st, rows, plog, p.at, true)
				}
			default:
				err = observe(tx, room, peer, st, detailRows(resp.Detail), plog, p.at, false)
			}
			if err != nil {
				return err
			}
			a.refused += refused
			return nil
		})
		if err == nil && a.observed {
			x.stored(room, peer, p.order)
		}
		return n, err
	}
	res, err := r.ingestChecked(ctx, rl, gen, checked.entries, nil, commit)
	if errors.Is(err, errPeerGone) {
		return appliedResp{gone: true}, nil
	}
	if err != nil {
		return appliedResp{}, err
	}
	for _, x := range res {
		if x.Disposition == members.Invalid {
			a.refused++
		}
	}
	return a, nil
}
