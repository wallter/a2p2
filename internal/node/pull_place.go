// The records that a peer sent, each put at its place in its stream or refused.

package node

import (
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

type placed struct {
	stored, repaired int
	blocked          map[streamKey]bool
	tooManyHeads     bool
	authors          map[string]bool
}

func (r *Rooms) place(tx *store.Tx, rl *roomLog, st members.State, look func(string) *core.VerifiedEntry,
	keys core.Keys, recs []checkedRecord, refused *int, now time.Time) (placed, error) {
	sp, err := tx.Savepoint()
	if err != nil {
		return placed{}, err
	}
	before := *refused
	p, err := r.placeEach(tx, rl, st, look, keys, recs, refused, now)
	if err != nil {
		return p, err // the transaction ends, and may have done so already
	}
	if !p.tooManyHeads {
		return p, sp.Release()
	}
	for _, deferred := range []bool{true, false} {
		if err := sp.Rollback(); err != nil {
			return p, err
		}
		if sp, err = tx.Savepoint(); err != nil {
			return p, err
		}
		*refused = before
		tx.DeferHeads(deferred)
		p, err = r.placeEach(tx, rl, st, look, keys, recs, refused, now)
		tx.DeferHeads(false)
		if err != nil {
			return p, err
		}
		if !deferred {
			break
		}
		over, err := tx.OverHeads(rl.id, sortedIDs(p.authors))
		if err != nil {
			return p, err
		}
		if !over {
			return p, sp.Release()
		}
	}
	return p, sp.Release()
}

func (r *Rooms) placeEach(tx *store.Tx, rl *roomLog, st members.State, look func(string) *core.VerifiedEntry,
	keys core.Keys, recs []checkedRecord, refused *int, now time.Time) (placed, error) {
	p := placed{blocked: map[streamKey]bool{}, authors: map[string]bool{}}
	for _, c := range recs {
		rec := c.rec
		if rec == nil {
			*refused++
			continue
		}
		a := rec.Author()
		k := streamKey{a, rec.Fields().Epoch}
		if rec.Fields().Room != rl.id {
			*refused++
			continue
		}
		if a != r.m.ID && !slices.Contains(st.Admitted, a) {
			*refused++
			continue
		}
		v, ok := c.verified(keys)
		if !ok {
			*refused++
			p.blocked[k] = true
			continue
		}
		out, err := tx.PutRecordPlanned(v, 0, r.recordPlan(st, look, v, now))
		if err != nil {
			return p, err
		}
		switch out {
		case store.OutcomeStored:
			p.stored++
			p.authors[a] = true
		case store.OutcomeRepaired:
			p.repaired++
		case store.OutcomeHeld:
		case store.OutcomeTooManyHeads:
			p.tooManyHeads = true
			*refused++
			p.blocked[k] = true
		case store.OutcomeFuture:
			r.m.waitsForDate(rl.id, a, k.epoch, rec.Fields().Created)
			*refused++
			p.blocked[k] = true
		default:
			*refused++
			p.blocked[k] = true
		}
	}
	return p, nil
}
