package node

// Receive: the single ingress for log entries — the batch a commit
// decides, and the store write around it.

import (
	"context"
	"errors"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

// Receive is the single ingress for log entries, whoever signed them:
// this machine on confirmation, a joiner's poll (step 4b), a pull or an
// offer (step 5). wires are wire objects exactly as received, in arrival
// order, and are one arrival batch. For each, in order: decode with the
// strict checks (S1 to S7, V1), the room (R1), the pinned create (C1) and
// the signature (G1); then the entries not held yet go to the room's
// members.Machine (C2 and C3: chain, parents, forks, settlement); then the
// batch is stored with the dispositions the machine returned, the member
// cache updated, requests raised for changes this machine's person can
// second, and, if this machine's own permission changed, the text it may
// hold re-decided and its agents' cursors seeded at its admission
// frontier, all in one transaction. gen, if not zero, is the generation
// the caller prepared under; a mismatch applies nothing
// (ErrStaleGeneration). A batch that changes nothing writes nothing.
//
// It returns one result per wire, in order; entries already held report
// their current disposition. On an error nothing was stored and the room
// is exactly as it was, so the same batch can be retried as if for the
// first time.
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

// completion is the request a batch approves.
type completion struct {
	request, entry string
	notCaughtUp    bool         // approved with ConfirmOpts.NotCaughtUpOK
	under          *store.Under // approved under a permission, not by a person (D98)
}

func (r *Rooms) ingest(ctx context.Context, rl *roomLog, gen int64, wires [][]byte, done *completion) ([]EntryResult, error) {
	return r.ingestWith(ctx, rl, gen, wires, done, nil)
}

// commitFn writes a decided batch (nil when no kept entry changed) together
// with whatever else its caller writes in the same transaction (the pull
// exchange: an offer or a page, and an observation). st, look and keys are
// the room's membership, entries and entry-carried keys as the batch
// leaves it: a record by an author whose grant is in b verifies under
// keys. It returns the batch number the store gave. An error writes
// nothing and leaves the room as it was.
type commitFn func(ctx context.Context, b *store.LogBatch, st members.State, look func(string) *core.VerifiedEntry, keys core.Keys) (int64, error)

// ingestWith is ingest with the store write done by commit, if not nil.
func (r *Rooms) ingestWith(ctx context.Context, rl *roomLog, gen int64, wires [][]byte, done *completion, commit commitFn) ([]EntryResult, error) {
	out := make([]EntryResult, len(wires))
	idx := make([]string, len(wires)) // the verified entry of each wire
	var fresh []*core.VerifiedEntry
	seen := map[string]bool{}
	// Parsed once: the entries, and why each that failed did.
	parsed := make([]*core.Entry, len(wires))
	perr := make([]error, len(wires))
	for i, w := range wires {
		parsed[i], perr[i] = core.ParseEntry(w)
	}
	keys := r.keysOf(rl, parsed...)
	for i := range wires {
		e, err := parsed[i], perr[i]
		if err != nil {
			out[i] = EntryResult{Disposition: members.Invalid, Reason: refusalCode(err)}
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
		v, err := e.Verified(keys)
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
	// keyless are the fresh entries whose author's key neither the stored
	// log nor another fresh entry carries (its only carrier was refused on
	// arrival): this batch can never keep them, so they are reported
	// unknown_key and left out before anything is decided. A batch of
	// nothing else takes the path of a batch with nothing new: no replay
	// of the room under the lock.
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
		fill() // nothing new that could be kept: nothing to decide or write
		if commit != nil {
			if _, err := commit(ctx, nil, rl.st, rl.lookup(nil), r.keysOf(rl)); err != nil {
				return nil, err
			}
		}
		r.raiseIfDue(ctx, rl)
		return out, nil
	}

	excluded := map[string]bool{}
	// evicted are rows kept before that the batch would move over a bound
	// (overBounds): held entries it releases as invalid, say. They leave
	// the log in the batch's commit, as a dropped entry does.
	evicted := map[string]bool{}
	// deferred are entries whose author's key the log the batch leaves
	// would not carry (unkeyed): not kept, so a start never meets an entry
	// it cannot verify. One of the batch may be received again once its
	// key is held; one kept before leaves the log, as a dropped entry does.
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
			// Undo and decide the batch again without them.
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
			// Decide the batch again with them out of the log.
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
			fill() // decided, but nothing kept changed: the machine is as the store
			if commit != nil {
				if _, err := commit(ctx, nil, rl.st, rl.lookup(nil), r.keysOf(rl)); err != nil {
					return nil, err
				}
			}
			r.raiseIfDue(ctx, rl)
			return out, nil
		}
		if err == nil {
			err = hookAt("ingest:apply")
			b.Now, b.Clock = r.m.now(), r.m.now // read again inside the write: an approval is judged against its invite's expiry then
		}
		var n int64
		// From before the commit until its state is published, a reader
		// of the membership waits (stateAt) [L1]: the store's change count
		// moves at the commit, State only at publish.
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
		_ = hookAt("ingest:publish") // tests: committed, not yet published
		publish(n)
		end()
		r.m.wakes.touch(rl.id)
		fill()
		// After the commit memory and disk agree: a failure here changes
		// nothing, and the committed batch is not reported as failed.
		_ = hookAt("ingest:committed")
		return out, nil
	}
}
