package node

import (
	"context"
	"errors"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

func (r *Rooms) Receive(ctx context.Context, room string, gen int64, wires ...[]byte) ([]EntryResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rl, err := r.room(room)
	if err != nil {
		return nil, err
	}
	if gen != 0 && gen != rl.gen {
		return nil, ErrStaleGeneration
	}
	return r.ingest(ctx, rl, gen, wires, nil)
}

type completion struct {
	request, entry string
	notCaughtUp    bool
	under          *store.Under
}

func (r *Rooms) ingest(ctx context.Context, rl *roomLog, gen int64, wires [][]byte, done *completion) ([]EntryResult, error) {
	return r.ingestWith(ctx, rl, gen, wires, done, nil)
}

type commitFn func(ctx context.Context, b *store.LogBatch, st members.State, look func(string) *core.VerifiedEntry, keys core.Keys) (int64, error)

func (r *Rooms) ingestWith(ctx context.Context, rl *roomLog, gen int64, wires [][]byte, done *completion, commit commitFn) ([]EntryResult, error) {
	return r.ingestChecked(ctx, rl, gen, parseEntries(wires), done, commit)
}

func (r *Rooms) ingestChecked(ctx context.Context, rl *roomLog, gen int64, entries []checkedEntry, done *completion, commit commitFn) ([]EntryResult, error) {
	out := make([]EntryResult, len(entries))
	idx := make([]string, len(entries))
	var fresh []*core.VerifiedEntry
	seen := map[string]bool{}

	keys := r.keysOf(rl, parsedEntries(entries)...)
	for i, c := range entries {
		e := c.e
		if c.bad != nil {
			out[i] = EntryResult{Disposition: members.Invalid, Reason: refusalCode(c.bad)}
			continue
		}
		f := e.Fields()
		out[i].ID = e.ID()
		switch {
		case f.Room != rl.id:
			out[i].Disposition, out[i].Reason = members.Invalid, CodeWrongRoom
			continue
		case f.Kind == core.EntryCreate && e.ID() != rl.createID:
			out[i].Disposition, out[i].Reason = members.Invalid, CodeSecondCreate
			continue
		}
		v, err := c.verified(keys)
		if err != nil {
			out[i].Disposition, out[i].Reason = members.Invalid, refusalCodeOr(err, CodeBadSignature)
			continue
		}
		idx[i] = v.ID()
		if _, kept := rl.state[v.ID()]; !kept && !seen[v.ID()] {
			fresh = append(fresh, v)
		}
		seen[v.ID()] = true
	}

	have := core.KeySet{}
	have.Add(r.m.key.Public())
	for _, e := range rl.ents {
		have.Add(e.Key())
	}
	for _, v := range fresh {
		have.Add(v.Key())
	}
	keyless := map[string]bool{}
	keyed := fresh[:0:0]
	for _, v := range fresh {
		if v.Fields().Kind != core.EntryCreate && have.Lookup(v.Author()) == nil {
			keyless[v.ID()] = true
		} else {
			keyed = append(keyed, v)
		}
	}
	fresh = keyed
	unkeyedResult := func(id string) members.Result {
		return members.Result{ID: id, Disposition: members.Dropped, Reason: core.CodeUnknownKey}
	}
	final := map[string]members.Result{}
	for id := range keyless {
		final[id] = unkeyedResult(id)
	}
	fill := func() {
		for i, id := range idx {
			switch x, ok := final[id]; {
			case id == "":
			case ok:
				out[i].Disposition, out[i].Reason = x.Disposition, x.Reason
			default:
				if row, ok := rl.state[id]; ok {
					out[i].Disposition, out[i].Reason = members.Disposition(row.State), row.Reason
				} else {
					out[i].Disposition, out[i].Reason = members.Invalid, ReasonKnownInvalid
				}
			}
		}
	}
	if len(fresh) == 0 {
		fill()
		if commit != nil {
			if _, err := commit(ctx, nil, rl.st, rl.lookup(nil), r.keysOf(rl)); err != nil {
				return nil, err
			}
		}
		r.raiseIfDue(ctx, rl)
		return out, nil
	}

	excluded := map[string]bool{}

	evicted := map[string]bool{}

	deferred := map[string]bool{}
	for {
		var batch []*core.VerifiedEntry
		for _, v := range fresh {
			if !excluded[v.ID()] {
				batch = append(batch, v)
			}
		}
		final = map[string]members.Result{}
		for _, x := range rl.mach.Receive(batch...) {
			if x.ID != "" {
				final[x.ID] = x
			}
		}
		for id := range deferred {
			final[id] = unkeyedResult(id)
		}
		for id := range evicted {
			final[id] = members.Result{ID: id, Disposition: members.Dropped, Reason: ReasonOverLimit}
		}
		settled, err := r.settleDrops(rl, batch, final)
		if err != nil {
			r.restore(rl)
			return nil, err
		}
		final = settled
		for id := range excluded {
			final[id] = members.Result{ID: id, Disposition: members.Dropped, Reason: ReasonOverLimit}
		}
		for id := range keyless {
			final[id] = unkeyedResult(id)
		}
		if over := r.overBounds(rl, batch, final); len(over) > 0 {

			r.restore(rl)
			if r.rooms[rl.id] != rl {
				return nil, errors.New("room could not be restored")
			}
			inBatch := map[string]bool{}
			for _, v := range batch {
				inBatch[v.ID()] = true
			}
			for _, id := range over {
				if inBatch[id] {
					excluded[id] = true
				} else {
					evicted[id] = true
				}
			}
			continue
		}
		if orphans := r.unkeyed(rl, batch, final, r.retainedKeys(rl, batch, final)); len(orphans) > 0 {

			r.restore(rl)
			if r.rooms[rl.id] != rl {
				return nil, errors.New("room could not be restored")
			}
			for _, id := range orphans {
				deferred[id] = true
			}
			continue
		}
		b, publish, err := r.stage(ctx, rl, gen, batch, final, done)
		if err == nil && b == nil {
			fill()
			if commit != nil {
				if _, err := commit(ctx, nil, rl.st, rl.lookup(nil), r.keysOf(rl)); err != nil {
					return nil, err
				}
			}
			r.raiseIfDue(ctx, rl)
			return out, nil
		}
		if err == nil {
			err = r.m.hookAt("ingest:apply")
			b.Now, b.Clock = r.m.now(), r.m.now
		}
		var n int64

		end := r.beginPublish(rl.id)
		switch {
		case err != nil:
		case commit != nil:
			byID := map[string]*core.VerifiedEntry{}
			for _, v := range batch {
				byID[v.ID()] = v
			}
			n, err = commit(ctx, b, rl.mach.State(), rl.lookup(byID), r.stagedKeys(rl, b, byID))
		default:
			n, err = r.m.st.ApplyLog(ctx, *b)
		}
		if err != nil {
			r.restore(rl)
			end()
			return nil, err
		}
		_ = r.m.hookAt("ingest:publish")
		publish(n)
		end()
		r.m.wakes.touch(rl.id)
		fill()

		_ = r.m.hookAt("ingest:committed")
		return out, nil
	}
}
