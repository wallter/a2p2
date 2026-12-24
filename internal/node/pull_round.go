package node

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"time"

	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func (x *Exchange) round(ctx context.Context, room, peer string, gen int64, o PullOpts, st *PullStats,
	run *carried) (bool, error) {
	key := [2]string{room, peer}
	var peerLog *store.PeerLog
	var base map[string]store.Observation
	sent := run.sent
	progress := false
	clean := true

	digest, detail, baseDetail := map[string]string{}, map[string]string{}, map[string]string{}
	learned := map[string][]wire.StreamDetail{}
	send := func(chunk []string, snap string, first bool) (prepared, *wire.PullResponse, error) {

		if st.Requests >= x.maxRequests {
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
		p, err := x.prepare(ctx, room, peer, gen, chunk, snap, first, o, base, run, peerLog, st.relog)
		if err != nil {
			ticket.cancel()
			return p, nil, err
		}
		waiting := o.WaitMS > 0 && st.Requests == 0 && snap == "" && !p.relog && !p.probe &&
			len(p.req.Offer) == 0 && len(p.req.Log.Entries) == 0
		if waiting {
			p.req.WaitMS = min(o.WaitMS, wire.MaxWaitMS)
			p.req.Push = true

			ticket.waits()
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
		st.Offered += p.fresh
		st.Given += len(p.req.Log.Entries)
		var resp *wire.PullResponse
		tctx := wire.WithAttempt(ctx, ticket)
		began := time.Now()
		if waiting && o.Stop != nil {
			resp, err = x.pullStoppable(tctx, peer, p.req, o.Stop)
		} else {
			resp, err = x.t.Pull(tctx, peer, p.req)
		}
		if err == nil && !waiting {
			ticket.answeredIn(time.Since(began))
		}
		var pe *wire.PullError
		if errors.As(err, &pe) && pe.Status == 429 {
			ticket.refused()
		}
		ticket.done()
		if aerr := x.answered(ctx, room, peer, gen, p.req, err); aerr != nil {
			return prepared{}, nil, errors.Join(err, aerr)
		}
		if err != nil {
			return p, nil, err
		}
		if resp.Pushed() { // it says what the peer held when it answered, not when the wait began
			p.order = x.next()
		}
		if err := checkResponse(resp, p.req, x.maxResponseBytes); err != nil {
			return p, nil, err
		}
		if x.book != nil {
			x.book.SameVersion(peer)
		}
		return p, resp, nil
	}

	apply := func(p prepared, resp *wire.PullResponse) (appliedResp, bool, error) {

		for _, r := range pageRecords(resp) {
			if r.rec != nil {
				sent[r.rec.ID()] = true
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
			x.r.m.secretsFound(room, a.carriers)
		}
		st.Responses++
		st.Stored += a.stored
		st.Repaired += a.repaired
		if a.entries {
			st.Entries++
		}
		if a.gone {

			if !a.entries || !resp.Log.More {
				return a, false, ErrPeerNotMember
			}
			st.relog, progress = true, true
			return a, true, nil
		}
		st.relog = false

		x.learnPeers(room, peer, resp.Peers)
		if x.files != nil {
			x.files.answerWants(room, peer, resp.Want)
			if len(resp.Want) > 0 {
				st.wants = resp.Want
			}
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

	needLog := p.probe && !sameSet(p.req.Log.Heads, resp.Log.Heads)
	if resp.Same && !needLog {
		same(p)
		return progress, nil
	}
	if resp.Pushed() {
		if a.closed {
			st.Same++
			st.Closed = true
		}
		return !a.closed, nil
	}
	open := resp
	fresh := a.entries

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
	tooLarge := func(n int) {
		st.TooLarge += n
		clean = false
	}
	from, before := x.resumed(room, peer, differingAuthors(own, open))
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
		progress = ok
	}
	if progress || !clean {
		x.setSeen(key, nil)
	} else {
		x.setSeen(key, &seenSums{server: open.Sum, own: p.own.sum(), gen: gen, at: x.r.m.now()})
	}
	return progress, nil
}

const pullQuietPages = 2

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
