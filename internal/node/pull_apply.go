// A peer's answer to a pull written into a room: log entries, records and what
// the peer holds, in one transaction.

package node

import (
	"context"
	"errors"
	"slices"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

type appliedResp struct {
	entries          bool
	stored, repaired int
	blocked          map[streamKey]bool
	refused          int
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
			a.stored, a.repaired, a.blocked = pl.stored, pl.repaired, pl.blocked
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
