package node

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

type served struct {
	own         summary
	ver         int64
	ok          bool
	needDigests bool
}

type built struct {
	rl       *roomLog
	gen      int64
	ver      int64
	sv       served
	resp     *wire.PullResponse
	items    []pageItem
	blocked  map[streamKey]bool
	unlisted []string
	held     bool
}

func (b *built) expiresBy(now time.Time) bool {
	for _, it := range b.items {
		if it.text && hasText(it.r.f.Kind) && store.TextExpired(it.r.f.Created, now) {
			return true
		}
	}
	return false
}

const (
	answerDigests = iota
	answerSame
	answerSeen
)

func (x *Exchange) answer(rl *roomLog, q *wire.PullRequest, own summary, needDigests bool, evidence func(string, bool) bool) int {
	if needDigests {
		return answerDigests
	}
	if es, _, _ := rl.entriesFor(q.Log.Heads, q.Log.Extra, true, x.maxResponseBytes, evidence); len(es) > 0 {
		return answerDigests
	}
	switch own.sum() {
	case q.Sum:
		return answerSame
	case q.Seen:
		return answerSeen
	}
	return answerDigests
}

func (x *Exchange) Serve(ctx context.Context, peer string, q *wire.PullRequest) (*wire.PullResponse, error) {
	if perr := q.Validate(); perr != nil {
		return nil, perr
	}
	if !core.ValidNode(peer) || peer == x.r.m.ID {
		return nil, wire.NotMember()
	}
	if x.isClosed() {
		return nil, wire.Refuse(503, wire.CodeUnavailable, "closing")
	}
	b, err := x.serve(ctx, peer, q)
	if err != nil {
		return nil, err
	}
	x.r.m.hearClock(peer, q.Date)
	if x.book != nil {
		x.book.SameVersion(peer)
	}
	if x.OnContact != nil {
		if _, member := x.r.memberOf(q.Room, peer); member {
			x.OnContact(peer)
		}
	}
	if q.WaitMS > 0 && b.resp.Same && (x.files == nil || !x.files.wantsDue(ctx, q.Room, peer)) {
		if b, err = x.hold(ctx, peer, q, b); err != nil {
			return nil, err
		}
		b.held = true
	}
	if x.atRelease != nil {
		x.atRelease(q.Room, peer, q)
	}
	return x.release(ctx, peer, q, b)
}

func unavailable(err error) error {
	var pe *wire.PullError
	if errors.As(err, &pe) {
		return pe
	}
	if !errors.As(err, new(*store.Fault)) && !errors.Is(err, context.Canceled) { // a fault has its own line
		slog.Warn("a pull of another machine could not be answered", "err", err)
	}
	return wire.Refuse(503, wire.CodeUnavailable, "")
}

func isNotMember(err error) bool {
	var pe *wire.PullError
	return errors.As(err, &pe) && pe.Code == wire.CodeNotMember
}

func (x *Exchange) serve(ctx context.Context, peer string, q *wire.PullRequest) (*built, error) {
	r := x.r

	if held, member := r.memberOf(q.Room, peer); !member {
		if !held || len(q.Log.Entries) == 0 {
			return nil, wire.NotMember()
		}
		done, wait := x.strangerEntries(sourceGroup(ctx), len(q.Log.Entries))
		if done == nil {
			e := wire.Refuse(429, wire.CodeRateLimited, "")
			e.RetryAfter = wait
			return nil, e
		}
		defer done()
	}
	if err := r.m.pruneIfDue(ctx); err != nil {
		return nil, unavailable(err)
	}
	checked, err := x.check(ctx, q.Room, peer, q.Log.Entries, func() []checkedRecord { return parseRecords(q.Offer) })
	if errors.Is(err, ErrNoRoom) {
		return nil, wire.NotMember()
	}
	if err != nil {
		return nil, unavailable(err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	rl := r.rooms[q.Room]
	if rl == nil {
		return nil, wire.NotMember()
	}
	now := r.m.now()
	wasMember := slices.Contains(rl.st.Members, peer)
	if wasMember {
		x.hear(q.Room, peer, q.Log.Heads, true)
		if x.book != nil {
			x.book.Heard(peer, q.Addrs, now)
		}
	} else {
		x.forget(q.Room, peer)
	}
	order := x.next()
	member := false
	var sv served
	var stored bool
	commit := func(ctx context.Context, b *store.LogBatch, st members.State, look func(string) *core.VerifiedEntry, keys core.Keys) (int64, error) {
		member = slices.Contains(st.Members, peer)
		if !member && !wasMember {
			return 0, wire.NotMember()
		}
		var n int64
		ver, err := r.m.st.Exchange(ctx, rl.id, rl.gen, func(tx *store.Tx) error {
			if b != nil {
				var err error
				if n, err = tx.ApplyLog(*b); err != nil {
					return err
				}
			}
			if !member {
				return nil
			}
			var refused int
			pl, err := r.place(tx, rl, st, look, keys, checked.records(), &refused, now)
			if err != nil {
				return err
			}
			v := r.m.newView(tx.Reader(), rl.id, now)
			own, err := r.summarize(v, st)
			if err != nil {
				return err
			}
			stored = n > 0 || pl.stored+pl.repaired > 0

			complete := len(q.Offer) > 0 && !q.OfferMore && refused == 0 &&
				len(q.Log.Entries) == 0 && q.WaitMS == 0 && q.Seen == ""
			sv = served{own: own, ok: true, needDigests: stored && !complete}
			plog := store.PeerLog{Heads: q.Log.Heads, Extra: q.Log.Extra}
			pushed, all := x.knownHave(rl.id, peer, q.Sum)
			switch {
			case q.Sum == "":

				err = observe(tx, rl.id, peer, st, detailRows(q.Detail), plog, now, false)
			case x.answer(rl, q, own, sv.needDigests, x.evidenceFor(rl.id, peer, false)) == answerSame:

				err = observe(tx, rl.id, peer, st, own.rows(), plog, now, true)
			case all && pushed.sum() == q.Sum:
				// It took all of the last push, and more came since. Without this a sender would see no
				// copy report for as long as messages follow each other closely.
				err = observe(tx, rl.id, peer, st, pushed.rows(), plog, now, true)
			default:
				err = tx.ObserveLog(rl.id, peer, now, plog)
			}
			if err != nil {
				return err
			}
			return nil
		})
		sv.ver = ver
		if err == nil && member {
			x.stored(rl.id, peer, order)
		}
		return n, err
	}
	_, err = r.ingestChecked(ctx, rl, 0, checked.entries, nil, commit)
	if err != nil {
		if isNotMember(err) {
			return nil, wire.NotMember()
		}
		return nil, unavailable(err)
	}
	if !member {
		return nil, wire.NotMember()
	}
	if !wasMember {
		x.hear(rl.id, peer, q.Log.Heads, true)
	}
	if stored {
		r.m.wakes.touch(rl.id)
		if x.files != nil {
			x.files.Soon(rl.id)
		}
	}
	b, err := x.respond(ctx, rl, peer, q, sv)
	if err != nil {
		return nil, unavailable(err)
	}
	return b, nil
}
