package node

// The server's side of a pull: Serve answers one request, answer decides its kind, serve builds it.

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

// ---- the server ----

// served is what steps 4 to 6 of 4.4 found, for step 8: this machine's
// summary at store version ver, and whether the request requires a full
// digest response even when the summaries match.
type served struct {
	own         summary
	ver         int64
	ok          bool
	needDigests bool
}

// built is a response as step 8 built it, and what it was built from.
type built struct {
	rl       *roomLog
	gen      int64
	ver      int64 // store.Changes the response reflects
	sv       served
	resp     *PullResponse
	items    []pageItem
	blocked  map[streamKey]bool // streams left out of the page
	unlisted []string           // evidence sent the peer could hold unlisted
	held     bool               // released after a hold: built again
}

// expiresBy says whether text chosen for the page has passed its
// retention time by now.
func (b *built) expiresBy(now time.Time) bool {
	for _, it := range b.items {
		if it.text && hasText(it.r.f.Kind) && store.TextExpired(it.r.f.Created, now) {
			return true
		}
	}
	return false
}

// Answers to an opening request.
const (
	answerDigests = iota // authors, digests and sum
	answerSame           // same: the summaries are equal now
	answerSeen           // same: nothing changed since a round that stored nothing
)

// answer compares the summaries after applying the offer (PROTOCOL 4.3).
// A waiting pull is held only while the answer is same.
func answer(rl *roomLog, q *PullRequest, own summary, needDigests bool, evidence func(string, bool) bool) int {
	if needDigests {
		return answerDigests
	}
	if es, _, _ := rl.entriesFor(q.Log.Heads, q.Log.Extra, true, maxResponseBytes, evidence); len(es) > 0 {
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

// Serve answers one pull request from peer, the node id the transport
// authenticated, in the order of PROTOCOL 4.4: the request's log
// entries (from a non-member only if they make it a member), the peer a
// member now, its offer and what it said it holds stored, all in one
// transaction; then the response; then, at the point where a held
// response is released, the room's generation and the peer's membership
// checked again and the response built again if anything was written
// since [RM2].
func (x *Exchange) Serve(ctx context.Context, peer string, q *PullRequest) (*PullResponse, error) {
	if perr := q.validate(); perr != nil {
		return nil, perr
	}
	if !core.ValidNode(peer) || peer == x.r.m.ID {
		return nil, notMember()
	}
	if x.isClosed() {
		return nil, pullErr(503, CodeUnavailable, "closing")
	}
	b, err := x.serve(ctx, peer, q)
	if err != nil {
		return nil, err
	}
	if q.WaitMS > 0 && b.resp.Same && (x.files == nil || !x.files.wantsDue(ctx, q.Room, peer)) {
		// Step 9: held while the answer would stay same (waiting.go), and
		// not at all while a want for the puller is due (PROTOCOL 10.4).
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
	var pe *PullError
	if errors.As(err, &pe) {
		return pe
	}
	return pullErr(503, CodeUnavailable, "")
}

func isNotMember(err error) bool {
	var pe *PullError
	return errors.As(err, &pe) && pe.Code == CodeNotMember
}

func (x *Exchange) serve(ctx context.Context, peer string, q *PullRequest) (*built, error) {
	r := x.r
	// Membership first (F3): a key that is not a member of the room here
	// keeps no state and takes no rooms lock. Only log entries can make it
	// one (T4), so a request without any, or for a room not held here, is
	// refused on the membership as last published (Rooms.State, a leaf
	// lock); one with entries is verified under the rooms lock, within a
	// budget shared out by source (strangerEntries).
	if held, member := r.memberOf(q.Room, peer); !member {
		if !held || len(q.Log.Entries) == 0 {
			return nil, notMember()
		}
		done, wait := x.strangerEntries(sourceGroup(ctx), len(q.Log.Entries))
		if done == nil {
			e := pullErr(429, CodeRateLimited, "")
			e.RetryAfter = wait
			return nil, e
		}
		defer done()
	}
	if err := r.m.pruneIfDue(ctx); err != nil {
		return nil, unavailable(err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	rl := r.rooms[q.Room]
	if rl == nil {
		return nil, notMember()
	}
	now := r.m.now()
	wasMember := slices.Contains(rl.st.Members, peer)
	if wasMember {
		x.hear(q.Room, peer, q.Log.Heads, true)
		if x.book != nil {
			// its own word on where it is, from the authenticated peer
			x.book.Heard(peer, q.Addrs, now)
		}
	} else {
		x.forget(q.Room, peer) // nothing is kept for a key not a member here
	}
	order := x.next() // received now: later than anything stored
	member := false
	var sv served
	var stored bool
	commit := func(ctx context.Context, b *store.LogBatch, st members.State, look func(string) *core.VerifiedEntry, keys core.Keys) (int64, error) {
		member = slices.Contains(st.Members, peer)
		if !member && !wasMember {
			return 0, notMember() // T4: a non-member's entries count only if they make it a member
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
			pl, err := r.place(tx, rl, st, look, keys, q.Offer, &refused, now)
			if err != nil {
				return err
			}
			v := r.m.newView(tx.Reader(), rl.id, now) // loaded only if summarize needs it
			own, err := r.summarize(v, st)
			if err != nil {
				return err
			}
			stored = n > 0 || pl.stored+pl.repaired > 0
			// D147: only a complete offer can close on equality after a
			// write. Waits must return immediately, seen could match an
			// old summary, and log changes may require another round.
			complete := len(q.Offer) > 0 && !q.OfferMore && refused == 0 &&
				len(q.Log.Entries) == 0 && q.WaitMS == 0 && q.Seen == ""
			sv = served{own: own, ok: true, needDigests: stored && !complete}
			plog := store.PeerLog{Heads: q.Log.Heads, Extra: q.Log.Extra}
			switch {
			case q.Sum == "":
				// What it holds of the authors of its detail.
				err = observe(tx, rl.id, peer, st, detailRows(q.Detail), plog, now, false)
			case answer(rl, q, own, sv.needDigests, x.evidenceFor(rl.id, peer, false)) == answerSame:
				// Its digests equal this machine's, as of now.
				err = observe(tx, rl.id, peer, st, own.rows(), plog, now, true)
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
	_, err := r.ingestWith(ctx, rl, 0, rawBytes(q.Log.Entries), nil, commit)
	if err != nil {
		if isNotMember(err) {
			return nil, notMember()
		}
		return nil, unavailable(err)
	}
	if !member {
		return nil, notMember()
	}
	if !wasMember {
		x.hear(rl.id, peer, q.Log.Heads, true) // made a member by its entries
	}
	if stored {
		r.m.wakes.touch(rl.id)
		if x.files != nil {
			x.files.Soon(rl.id) // manifests of headers the request brought (PROTOCOL 10.2)
		}
	}
	b, err := x.respond(ctx, rl, peer, q, sv)
	if err != nil {
		return nil, unavailable(err)
	}
	return b, nil
}
