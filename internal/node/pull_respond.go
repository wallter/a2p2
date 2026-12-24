package node

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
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

const wireMargin = 1 << 10

func (x *Exchange) respond(ctx context.Context, rl *roomLog, peer string, q *wire.PullRequest, sv served) (*built, error) {
	r := x.r
	st := rl.st
	heads, extra := rl.logHeads()
	b := &built{rl: rl, gen: rl.gen, ver: r.m.st.Changes(), sv: sv}
	resp := &wire.PullResponse{V: wire.PullVersion, Log: wire.PullLog{Heads: heads, Extra: extra}}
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
		if x.answer(rl, q, own, sv.needDigests, x.evidenceFor(rl.id, peer, false)) != answerDigests {
			resp.Same = true
			if q.Push {
				x.remember(rl.id, peer, q.Sum, own)
			}
			return b, nil
		}
		resp.Authors = slices.Sorted(slices.Values(st.Admitted))
		if len(own.digests) > 0 {
			resp.Digests = own.digests
		}
		resp.Sum = own.sum()
		entries(x.maxResponseBytes - jsonSize(resp) - wireMargin)
		return b, nil
	}
	err := r.m.view(ctx, rl.id, func(v *roomView) error {
		own, err := r.summarize(v, st)
		if err != nil {
			return err
		}

		resp.Detail = map[string][]wire.StreamDetail{}
		budget := x.maxResponseBytes - jsonSize(resp) - wireMargin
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

func (x *Exchange) release(ctx context.Context, peer string, q *wire.PullRequest, b *built) (*wire.PullResponse, error) {
	r := x.r
	if err := r.m.pruneIfDue(ctx); err != nil {
		return nil, unavailable(err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	rl := r.rooms[q.Room]
	switch {
	case rl == nil, !slices.Contains(rl.st.Members, peer):
		return nil, wire.NotMember()
	case rl != b.rl || rl.gen != b.gen:
		return nil, wire.Refuse(503, wire.CodeUnavailable, "room changed")
	}
	if b.held || r.m.st.Changes() != b.ver || b.expiresBy(r.m.now()) {

		sv := b.sv
		sv.ok = false
		nb, err := x.respond(ctx, rl, peer, q, sv)
		if err != nil {
			return nil, unavailable(err)
		}
		b = nb
	}
	if q.Push && !b.resp.Same && len(b.resp.Log.Entries) == 0 {
		if err := x.push(ctx, rl, peer, q.Sum, b); err != nil {
			return nil, unavailable(err)
		}
	}
	resp := b.resp
	resp.Page = nil
	for _, it := range b.items {
		resp.Page = append(resp.Page, json.RawMessage(it.wire()))
	}
	resp.Peers = nil
	if q.Sum != "" && q.Peers && x.book != nil {

		var others []string
		for _, n := range rl.st.Members {
			if n != peer && n != r.m.ID {
				others = append(others, n)
			}
		}
		if ps := x.book.Peers(others); len(ps) > 0 && jsonSize(resp)+jsonSize(ps)+wireMargin <= x.maxResponseBytes {
			resp.Peers = ps
		}
	}
	resp.Want = nil
	if x.files != nil {

		resp.Want = x.files.wantsFor(ctx, rl.id, peer, x.maxResponseBytes-jsonSize(resp)-wireMargin-16)
	}

	note := x.evidenceFor(rl.id, peer, true)
	for _, id := range b.unlisted {
		note(id, true)
	}
	x.paged(rl.id, peer, q, b.blocked, b.items)
	x.exchanged(rl.id, peer)

	r.caughtUpLocked(rl.id, peer, b.gen, q.Log.Heads)
	return resp, nil
}

func hasText(k core.Kind) bool { return k == core.KindMessage || k == core.KindReplace }
