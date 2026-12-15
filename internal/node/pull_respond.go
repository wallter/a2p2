package node

// Answering a continuing request: the detail it asks for, the page and the log entries that go with it.

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	x := slices.Clone(a)
	y := slices.Clone(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}

func jsonSize(v any) int {
	b, _ := json.Marshal(v)
	return len(b)
}

func wiresSize(ws []json.RawMessage) int {
	n := 0
	for _, w := range ws {
		n += len(w) + 1
	}
	return n
}

// wireMargin is left free in every budget for separators and field names
// the size of a message without its lists does not count.
const wireMargin = 1 << 10

// respond is step 8: to an opening request, same or this machine's
// authors, digests and sum with the log entries the peer lacks; to a
// continuing one, this machine's detail for the request's detail authors
// and their page, with log entries; all within the response limit. sv is
// a summary to reuse if nothing was written since it was made. r.mu is
// held.
func (x *Exchange) respond(ctx context.Context, rl *roomLog, peer string, q *PullRequest, sv served) (*built, error) {
	r := x.r
	st := rl.st
	heads, extra := rl.logHeads()
	b := &built{rl: rl, gen: rl.gen, ver: r.m.st.Changes(), sv: sv}
	resp := &PullResponse{V: PullVersion, Log: PullLog{Heads: heads, Extra: extra}}
	b.resp = resp
	entries := func(budget int) {
		resp.Log.Entries, resp.Log.More, b.unlisted = rl.entriesFor(q.Log.Heads, q.Log.Extra, true, budget,
			x.evidenceFor(rl.id, peer, false))
	}
	own := sv.own
	if q.Sum != "" {
		if !sv.ok || sv.ver != b.ver {
			if err := r.m.viewLazy(ctx, rl.id, func(v *roomView) (err error) {
				own, err = r.summarize(v, st)
				return err
			}); err != nil {
				return nil, err
			}
		}
		if answer(rl, q, own, sv.needDigests, x.evidenceFor(rl.id, peer, false)) != answerDigests {
			resp.Same = true
			return b, nil
		}
		resp.Authors = slices.Sorted(slices.Values(st.Admitted))
		if len(own.digests) > 0 {
			resp.Digests = own.digests
		}
		resp.Sum = own.sum()
		entries(maxResponseBytes - jsonSize(resp) - wireMargin)
		return b, nil
	}
	err := r.m.view(ctx, rl.id, func(v *roomView) error {
		own, err := r.summarize(v, st)
		if err != nil {
			return err
		}
		// Detail first, in the order asked: the first author's in the
		// whole budget, the others' while the detail stays within half of
		// it, so the page has room; the rest is left out for the requester
		// to ask again (4.3 step 5).
		resp.Detail = map[string][]store.StreamDetail{}
		budget := maxResponseBytes - jsonSize(resp) - wireMargin
		whole := budget
		var authors []string
		for i, a := range sortedIDs(q.Detail) {
			d := own.detailOf(a)
			n := jsonSize(d) + len(a) + 4
			if n > budget || i > 0 && whole-budget+n > whole/2 {
				break
			}
			resp.Detail[a], budget = d, budget-n
			if slices.Contains(st.Admitted, a) {
				authors = append(authors, a)
			}
		}
		entries(budget / 2)
		budget -= wiresSize(resp.Log.Entries)
		var cut bool
		b.blocked = x.blockedFor(rl.id, peer, q)
		b.items, cut, err = x.buildPage(v, readableBy(v, st.Permissions[peer]), q.Detail, authors, nil,
			b.blocked, x.pageLimit, budget)
		resp.More = cut
		return err
	})
	if err != nil {
		return nil, err
	}
	return b, nil
}

// release is step 10: the room must be the one the response was built in
// (not left and joined again) and the peer still a member; if anything was
// written since, or text chosen for the page has passed its retention
// time, the response is built again (prune, log, digests, page), so no
// text withdrawn, voided, expired or no longer permitted meanwhile goes
// out.
func (x *Exchange) release(ctx context.Context, peer string, q *PullRequest, b *built) (*PullResponse, error) {
	r := x.r
	if err := r.m.pruneIfDue(ctx); err != nil {
		return nil, unavailable(err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	rl := r.rooms[q.Room]
	switch {
	case rl == nil, !slices.Contains(rl.st.Members, peer):
		return nil, notMember() // membership first, in whatever generation is held now
	case rl != b.rl || rl.gen != b.gen:
		return nil, pullErr(503, CodeUnavailable, "room changed")
	}
	if b.held || r.m.st.Changes() != b.ver || b.expiresBy(r.m.now()) {
		// Built again: after a hold always (text can pass its retention
		// time with nothing written), otherwise if anything was written
		// or text on the page has expired since it was built.
		sv := b.sv
		sv.ok = false
		nb, err := x.respond(ctx, rl, peer, q, sv)
		if err != nil {
			return nil, unavailable(err)
		}
		b = nb
	}
	resp := b.resp
	resp.Page = nil
	for _, it := range b.items {
		resp.Page = append(resp.Page, json.RawMessage(it.wire()))
	}
	resp.Peers = nil
	if q.Sum != "" && q.Peers && x.book != nil {
		// Asked for: in a same answer as in a digests one, never otherwise.
		// Other members with addresses, within the response limit.
		var others []string
		for _, n := range rl.st.Members {
			if n != peer && n != r.m.ID {
				others = append(others, n)
			}
		}
		if ps := x.book.peers(others); len(ps) > 0 && jsonSize(resp)+jsonSize(ps)+wireMargin <= maxResponseBytes {
			resp.Peers = ps
		}
	}
	resp.Want = nil
	if x.files != nil {
		// Wants of the puller's files when it cannot be dialled, in what
		// the answer leaves of its limit (PROTOCOL 10.4).
		resp.Want = x.files.wantsFor(ctx, rl.id, peer, maxResponseBytes-jsonSize(resp)-wireMargin-16)
	}
	// What goes out is noted: evidence the peer cannot list, once; the
	// page's streams, to find those blocked at the peer.
	note := x.evidenceFor(rl.id, peer, true)
	for _, id := range b.unlisted {
		note(id, true)
	}
	x.paged(rl.id, peer, q, b.blocked, b.items)
	x.exchanged(rl.id, peer)
	// The serving half of "caught up" (DESIGN section 3), only for a
	// response released: peer, the key the transport authenticated, is a
	// member now, in the generation its request was applied in, and if
	// every log head the request named is accepted here, this machine
	// holds that member's log. So a hub that can dial none of its members
	// catches up when one of them pulls from it.
	r.caughtUpLocked(rl.id, peer, b.gen, q.Log.Heads)
	return resp, nil
}

func hasText(k core.Kind) bool { return k == core.KindMessage || k == core.KindReplace }
