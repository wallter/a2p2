package node

// What a decided batch writes: the bounds a room keeps to, the entries
// it stores, and the refusals it raises.

import (
	"context"
	"errors"
	"sort"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

// raiseIfDue retries raiseWaiting for a room whose last attempt failed.
// The caller holds mu; a failure is left for the next try.
func (r *Rooms) raiseIfDue(ctx context.Context, rl *roomLog) {
	if rl.raiseDue {
		_ = r.raiseWaiting(ctx, rl)
	}
}

// overBounds returns the entries, latest first, that would take the room
// over MaxRefusedDependants or MaxInvalidKept: of batch, and of the rows
// kept before that final moves into one of those classes (held entries
// the batch releases as invalid, say), which came before the batch.
func (r *Rooms) overBounds(rl *roomLog, batch []*core.VerifiedEntry, final map[string]members.Result) []string {
	const (
		other = iota
		invalid
		refusedDep
	)
	class := func(d, reason string) int {
		switch {
		case d == string(members.Invalid):
			return invalid
		case d == string(members.Refused) && reason != members.ReasonForkRefused:
			return refusedDep
		}
		return other
	}
	n := map[int]int{}
	var moved []string // rows final moves into a bounded class
	for id, row := range rl.state {
		x, ok := final[id]
		if !ok {
			n[class(row.State, row.Reason)]++
			continue
		}
		c := class(string(x.Disposition), x.Reason)
		n[c]++
		if c != other && c != class(row.State, row.Reason) {
			moved = append(moved, id)
		}
	}
	sort.Slice(moved, func(i, j int) bool {
		a, b := rl.state[moved[i]], rl.state[moved[j]]
		if a.Batch != b.Batch {
			return a.Batch < b.Batch
		}
		return a.Pos < b.Pos
	})
	cand := moved
	for _, v := range batch {
		if x, ok := final[v.ID()]; ok {
			n[class(string(x.Disposition), x.Reason)]++
			cand = append(cand, v.ID())
		}
	}
	limit := map[int]int{invalid: MaxInvalidKept, refusedDep: MaxRefusedDependants}
	var over []string
	for i := len(cand) - 1; i >= 0; i-- {
		x := final[cand[i]]
		if c := class(string(x.Disposition), x.Reason); c != other && n[c] > limit[c] {
			n[c]--
			over = append(over, cand[i])
		}
	}
	return over
}

// keptDisposition says whether an entry so decided is stored in the log.
func keptDisposition(d members.Disposition) bool {
	return d == members.Accepted || d == members.Held || d == members.Refused || d == members.Invalid
}

// stage works out what a decided batch writes, and returns the batch and
// the function that publishes it to rl once committed; a nil batch means
// nothing kept changed.
func (r *Rooms) stage(ctx context.Context, rl *roomLog, gen int64, batch []*core.VerifiedEntry,
	final map[string]members.Result, done *completion) (*store.LogBatch, func(int64), error) {
	kept := keptDisposition
	b := &store.LogBatch{Room: rl.id, Gen: gen, Now: r.m.now()}
	byID := map[string]*core.VerifiedEntry{}
	fresh := map[string]int{} // position in this batch, for raise's order
	for _, v := range batch {
		byID[v.ID()] = v
		if x, ok := final[v.ID()]; ok && kept(x.Disposition) {
			row := entryRow(v)
			row.State, row.Reason = string(x.Disposition), x.Reason
			fresh[v.ID()] = len(b.New) + 1
			b.New = append(b.New, row)
		}
	}
	for _, id := range sortedIDs(final) {
		x := final[id]
		old, was := rl.state[id]
		switch {
		case !was:
		case !kept(x.Disposition):
			b.Gone = append(b.Gone, id)
		case string(x.Disposition) != old.State || x.Reason != old.Reason:
			b.Changed = append(b.Changed, store.LogRow{ID: id, State: string(x.Disposition), Reason: x.Reason})
		}
	}
	if len(b.New) == 0 && len(b.Changed) == 0 && len(b.Gone) == 0 && done == nil {
		return nil, nil, nil
	}
	st := rl.mach.State()
	look := rl.lookup(byID)
	cache := r.memberCache(st, look)
	for _, n := range sortedIDs(cache) {
		if m, ok := rl.cache[n]; !ok || m != cache[n] {
			b.Members = append(b.Members, cache[n])
		}
	}
	for _, n := range sortedIDs(rl.cache) {
		if _, ok := cache[n]; !ok {
			b.MembersGone = append(b.MembersGone, n)
		}
	}
	keep := ""
	if done != nil {
		keep = done.request
	}
	x, err := r.raise(ctx, rl, st, look, fresh, keep)
	if err != nil {
		return nil, nil, err
	}
	b.Requests, b.Fail, b.FailReason = x.reqs, x.stale, ReasonNotWaiting
	if done != nil {
		b.Complete, b.Entries, b.NotCaughtUp = done.request, done.entry, done.notCaughtUp
		b.Under = done.under
	}
	perm := r.permKey(st)
	if p, member := st.Permissions[r.m.ID]; member && perm != rl.perm {
		from := readFrom(p, look)
		b.Access = func(rd *store.Reader) (store.Access, error) {
			return r.access(rd, rl.id, p, from), nil
		}
	}
	publish := func(n int64) {
		for i, row := range b.New {
			row.Header, row.Sig, row.Batch, row.Pos = nil, nil, n, i+1
			rl.ents[row.ID], rl.state[row.ID] = byID[row.ID], row
		}
		for _, row := range b.Changed {
			old := rl.state[row.ID]
			old.State, old.Reason = row.State, row.Reason
			rl.state[row.ID] = old
		}
		for _, id := range b.Gone {
			delete(rl.ents, id)
			delete(rl.state, id)
		}
		rl.st, rl.perm, rl.cache = st, perm, cache
		rl.raiseDue = false // raise ran for this state, in the same commit
		r.setState(rl.id, &rl.st)
		r.setFrontier(rl)
	}
	return b, publish, nil
}

func refusalCode(err error) string {
	var rf *core.Refusal
	if errors.As(err, &rf) {
		return rf.Code
	}
	return "bad_json"
}

func sortedIDs[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
