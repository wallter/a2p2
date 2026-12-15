package node

// One round of a pull: send the request, read the answer, apply it, and decide whether to continue.

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// round runs one round of an exchange and reports whether it made
// progress: a record, text or entry stored here, or stored by the peer as
// its response shows (its log heads moved after entries were given, or
// its digest or detail of an author whose records were offered changed);
// or, when it stored nothing, whether the peer's detail first learned in
// it lets the next round offer something (4.3 step 3). Cuts only justify
// the next request of the round; one that does not advance ends quietly.
// A round that stored nothing and was clean (nothing refused, skipped,
// stalled or too large) leaves the peer's sum as seen.
func (x *Exchange) round(ctx context.Context, room, peer string, gen int64, o PullOpts, st *PullStats,
	sent map[string]bool) (bool, error) {
	key := [2]string{room, peer}
	var peerLog *store.PeerLog
	var base map[string]store.Observation // the observation the round's offer is built on
	progress := false
	clean := true
	// What the peer was last seen to hold of each author, to tell whether
	// it stored what it was given; and its detail learned in this round
	// that differs from base.
	digest, detail, baseDetail := map[string]string{}, map[string]string{}, map[string]string{}
	learned := map[string][]store.StreamDetail{}
	send := func(chunk []string, snap string, first bool) (prepared, *PullResponse, error) {
		// An exchange sends at most pullMaxRequests. Every request is
		// admitted by the peer's budget first, a slot and then a token;
		// only then is it prepared, so the membership check is the one at
		// dispatch and writes made while waiting go in it.
		if st.Requests >= pullMaxRequests {
			return prepared{}, nil, errPullCapped
		}
		var stop <-chan struct{}
		if o.WaitMS > 0 && st.Requests == 0 && snap == "" {
			stop = o.Stop
		}
		ticket, err := x.budget.admit(ctx, peer, stop)
		if err != nil {
			return prepared{}, nil, err
		}
		p, err := x.prepare(ctx, room, peer, gen, chunk, snap, first, o, base, sent, peerLog, st.relog)
		if err != nil {
			ticket.cancel()
			return p, nil, err
		}
		waiting := o.WaitMS > 0 && st.Requests == 0 && snap == "" && !p.relog && !p.probe &&
			len(p.req.Offer) == 0 && len(p.req.Log.Entries) == 0
		if waiting {
			p.req.WaitMS = min(o.WaitMS, MaxWaitMS)
			// Held at the peer once it has it: the slot goes back then, at
			// the latest.
			ticket.admitAfter(pullAdmitAfter)
		}
		if base == nil {
			base = p.old
			if base == nil {
				base = map[string]store.Observation{}
			}
			for a, ob := range base {
				digest[a] = ob.Digest
				if ob.Detail != nil {
					detail[a] = string(mustJSON(ob.Detail))
					baseDetail[a] = detail[a]
				}
			}
		}
		st.Requests++
		st.Offered += len(p.req.Offer)
		st.Given += len(p.req.Log.Entries)
		var resp *PullResponse
		tctx := context.WithValue(ctx, attemptKey{}, ticket) // further addresses pay too (PullAttempt)
		if waiting && o.Stop != nil {
			resp, err = x.pullStoppable(tctx, peer, p.req, o.Stop)
		} else {
			resp, err = x.t.Pull(tctx, peer, p.req)
		}
		ticket.done()
		if aerr := x.answered(ctx, room, peer, gen, p.req, err); aerr != nil {
			return prepared{}, nil, errors.Join(err, aerr)
		}
		if err != nil {
			return p, nil, err
		}
		if err := checkResponse(resp, p.req); err != nil {
			return p, nil, err
		}
		return p, resp, nil
	}
	// apply applies resp and says whether something was stored, here or
	// by the peer as resp shows.
	apply := func(p prepared, resp *PullResponse) (appliedResp, bool, error) {
		// What the peer sent, it holds: never offer it back.
		for _, w := range resp.Page {
			if rec, err := core.ParseRecord(w); err == nil {
				sent[rec.ID()] = true
			}
		}
		peerLog = &store.PeerLog{Heads: resp.Log.Heads, Extra: resp.Log.Extra}
		st.heads = resp.Log.Heads
		a, err := x.apply(ctx, room, peer, gen, p, resp)
		if err != nil {
			return a, false, err
		}
		if a.stored+a.repaired > 0 {
			x.r.m.wakes.touch(room)
		}
		st.Responses++
		st.Stored += a.stored
		st.Repaired += a.repaired
		if a.entries {
			st.Entries++
		}
		if a.gone {
			// Its entries removed the peer here. If more follow, they may
			// admit it again (a batch that does is taken, Exchange.apply):
			// the log goes on, and nothing else of the answer is taken.
			if !a.entries || !resp.Log.More {
				return a, false, ErrPeerNotMember
			}
			st.relog, progress = true, true
			return a, true, nil
		}
		st.relog = false
		// Only from a member: a refused answer leaves nothing behind.
		x.learnPeers(room, peer, resp.Peers)
		if x.files != nil {
			x.files.answerWants(room, peer, resp.Want)
		}
		moved := a.entries || a.stored+a.repaired > 0
		if len(p.req.Log.Entries) > 0 && !resp.Same && p.heads != nil && !sameSet(p.heads, resp.Log.Heads) {
			moved = true
		}
		if p.req.Sum != "" && !resp.Same {
			for au := range p.offered {
				if resp.Digests[au] != digest[au] {
					moved = true
				}
			}
			digest = maps.Clone(resp.Digests)
		}
		for au, d := range resp.Detail {
			j := string(mustJSON(d))
			if p.offered[au] && j != detail[au] {
				moved = true
			}
			if j != baseDetail[au] {
				learned[au] = d
			} else {
				delete(learned, au)
			}
			detail[au] = j
		}
		if moved {
			progress = true
		}
		if a.refused > 0 || len(a.blocked) > 0 {
			clean = false
		}
		return a, moved, nil
	}
	same := func(p prepared) {
		st.Same++
		st.Closed = p.req.Seen == ""
		if p.req.Seen != "" {
			st.SeenSame++
		}
	}

	// relogged reads the rest of the log of a peer whose answer removed
	// it here, until a page admits it again (the round is over: the next
	// one starts afresh) or one does not (ErrPeerNotMember).
	relogged := func() (bool, error) {
		for st.relog {
			p, resp, err := send(nil, "", false)
			if err != nil {
				return false, err
			}
			if _, _, err := apply(p, resp); err != nil {
				return false, err
			}
		}
		return true, nil
	}

	st.Closed = false
	p, resp, err := send(nil, "", st.Rounds == 1)
	if p.probe && isNotMember(err) {
		// The peer may need our admission entry. answered marked the
		// next request for a full log. Pay the normal budget for it now.
		p, resp, err = send(nil, "", false)
	}
	if err != nil {
		return false, err
	}
	a, _, err := apply(p, resp)
	if err != nil {
		return false, err
	}
	if st.relog {
		return relogged()
	}
	// A same answer compares record summaries. It cannot tell us that
	// the server has our membership entries. Send missing entries now.
	needLog := p.probe && !sameSet(p.req.Log.Heads, resp.Log.Heads)
	if resp.Same && !needLog {
		same(p)
		return progress, nil
	}
	open := resp
	fresh := a.entries // the room log changed: Admitted may have
	// The opening again while its log or offer was cut. A page can move
	// nothing because another member delivered the same entries while it
	// was on the way: the opening goes on until pullQuietPages running
	// moved nothing.
	quiet := 0
	for needLog || resp.Log.More || p.logCut || p.offerCut {
		needLog = false
		var moved bool
		if p, resp, err = send(nil, "", false); err != nil {
			return false, err
		}
		if a, moved, err = apply(p, resp); err != nil {
			return false, err
		}
		if st.relog {
			return relogged()
		}
		if resp.Same {
			same(p)
			return progress, nil
		}
		open, fresh = resp, fresh || a.entries
		if quiet = quietAfter(quiet, moved); quiet >= pullQuietPages {
			st.Stalled++
			clean = false
			break
		}
	}
	own := p.own
	if fresh {
		if own, err = x.ownSummary(ctx, room, gen); err != nil {
			return false, err
		}
	}
	var takes []string
	for _, au := range own.authors {
		if slices.Contains(open.Authors, au) {
			takes = append(takes, au)
		}
	}
	tooLarge := func(n int) {
		st.TooLarge += n
		clean = false
	}
	from, before := x.resumed(room, peer, differ(takes, own.digests, open.Digests))
	queue, big := chunks(own, p.base, from)
	q2, b2 := chunks(own, p.base, before)
	queue, big = append(queue, q2...), append(big, b2...)
	if len(big) > 0 {
		tooLarge(len(big))
	}
	for len(queue) > 0 {
		active := queue[0]
		queue = queue[1:]
		blocked := map[streamKey]bool{}
		quiet := 0
		for len(active) > 0 {
			var moved bool
			st.resume = active[0]
			if p, resp, err = send(active, open.Sum, false); err != nil {
				return false, err
			}
			if a, moved, err = apply(p, resp); err != nil {
				return false, err
			}
			if st.relog {
				return relogged()
			}
			// Detail the response left out is asked for again; an author
			// whose detail alone did not fit is skipped (4.3 step 5).
			if n := len(resp.Detail); n < len(active) {
				rest := active[n:]
				if n == 0 {
					tooLarge(1)
					rest = rest[1:]
				}
				if len(rest) > 0 {
					queue = append([][]string{rest}, queue...)
				}
				active = active[:n]
			}
			if len(active) == 0 || !resp.More && !resp.Log.More && !p.offerCut && !p.logCut {
				break
			}
			// A stream newly blocked here: the peer leaves it out of the next
			// page, so the others go on.
			grew := false
			for k := range a.blocked {
				if !blocked[k] {
					blocked[k], grew = true, true
				}
			}
			if quiet = quietAfter(quiet, moved || grew); quiet >= pullQuietPages {
				st.Stalled++
				clean = false
				break
			}
		}
	}
	st.resume = ""
	x.setResume(room, peer, "")
	if !progress && o.Offer && len(learned) > 0 {
		ok, err := x.offerable(ctx, room, peer, gen, learned, sent)
		if err != nil {
			return false, err
		}
		progress = ok // one more round carries the offer
	}
	if progress || !clean {
		x.setSeen(key, nil)
	} else {
		x.setSeen(key, &seenSums{server: open.Sum, own: p.own.sum(), gen: gen, at: x.r.m.now()})
	}
	return progress, nil
}

// pullQuietPages is how many continuations running may move nothing
// before the request chain ends (round).
const pullQuietPages = 2

// quietAfter counts a continuation that moved nothing, or ends the count.
func quietAfter(quiet int, moved bool) int {
	if moved {
		return 0
	}
	return quiet + 1
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}
