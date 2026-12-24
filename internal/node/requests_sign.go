package node

import (
	"context"
	"math"
	"slices"
	"sort"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

func (r *Rooms) sign(ctx context.Context, rl *roomLog, q store.Request, before ...*core.VerifiedEntry) (*core.VerifiedEntry, error) {
	f := core.EntryFields{Room: rl.id, Kind: core.EntryKind(q.Kind), Target: q.Node, Name: q.Name,
		Seq: 1, Created: r.m.now()}
	if f.Kind == core.EntryAdd || f.Kind == core.EntryAdmin {

		if f.TargetKey = r.keyFor(ctx, rl, q, before); f.TargetKey == nil {
			return nil, userErr("cannot sign the change: the key of %s is not known here; it is kept when that machine opens its invite", short(q.Node))
		}
	}
	parentOf := map[string]bool{}
	var accepted []string
	look := map[string]*core.VerifiedEntry{}
	for _, v := range before {
		look[v.ID()] = v
	}
	for id, v := range rl.ents {
		if rl.state[id].State == store.LogAccepted {
			look[id] = v
		}
	}
	for _, id := range sortedIDs(look) {
		accepted = append(accepted, id)
		ef := look[id].Fields()
		for _, p := range ef.Parents {
			parentOf[p] = true
		}
		if look[id].Author() == r.m.ID && ef.Seq >= f.Seq {
			f.Seq, f.Prev = ef.Seq+1, id
		}
	}
	for _, id := range accepted {
		if !parentOf[id] || id == f.Prev {
			f.Parents = append(f.Parents, id)
		}
	}
	f.Parents = slices.Compact(f.Parents)
	if q.Action == ActionAdmit || q.Action == ActionAdmitAdmin {
		f.History = q.History
		if !q.History || fromWithHistory {
			from, err := r.heads(ctx, rl.id)
			if err != nil {
				return nil, err
			}
			f.From = from
		}
	}
	r.signs++
	e, err := core.NewEntry(r.m.key, f)
	if err != nil {
		return nil, userErr("cannot sign the change: %v", err)
	}
	return e.Verified(r.m.ownKeys())
}

func (r *Rooms) heads(ctx context.Context, room string) (map[string][]string, error) {
	out := map[string][]string{}
	err := r.m.view(ctx, room, func(v *roomView) error {
		authors := map[string]bool{}
		for _, s := range v.streams {
			authors[s.Author] = true
		}
		for _, a := range sortedIDs(authors) {
			ls, err := v.ownHeads(a)
			if err != nil {
				return err
			}
			if len(ls) > maxHeadsPerAuthor {
				return userErr("cannot sign the grant: machine %s has %d heads in this room, more than a grant may carry (%d)",
					short(a), len(ls), maxHeadsPerAuthor)
			}
			for _, l := range ls {
				out[a] = append(out[a], l.ID)
			}
		}
		return nil
	})
	if len(out) == 0 {
		out = nil
	}
	return out, err
}

type raising struct {
	reqs  []store.Request
	stale []string
}

func (r *Rooms) raise(ctx context.Context, rl *roomLog, st members.State, look func(string) *core.VerifiedEntry,
	fresh map[string]int, keep string) (raising, error) {
	var out raising
	if !slices.Contains(st.Admins, r.m.ID) {
		return out, nil
	}
	waiting := func(id string) *core.VerifiedEntry {
		if eff, ok := st.Effects[id]; !ok || eff.Applied || eff.Reason != members.ReasonNeedsSecond {
			return nil
		}
		return look(id)
	}
	removesAdmin := func(f core.EntryFields) bool {
		return f.Kind == core.EntryRemove && slices.Contains(st.Admins, f.Target)
	}
	var cands []string
	for id := range st.Effects {
		v := waiting(id)
		if v == nil || v.Author() == r.m.ID {
			continue
		}
		if f := v.Fields(); f.Kind != core.EntryAdmin && f.Kind != core.EntryRemove || f.Target == r.m.ID {
			continue
		}
		cands = append(cands, id)
	}
	if err := r.m.hookAt("ingest:requests"); err != nil {
		return out, err
	}

	pending, err := r.m.st.SecondingRequests(ctx, rl.id, true)
	if err != nil {
		return out, err
	}
	asked := map[string]bool{}
	bySigner := map[string]int{}
	removing := map[[2]string]bool{}
	total := 0
	for _, q := range pending {
		asked[q.Seconds] = true
		v := waiting(q.Seconds)
		if v == nil {
			if q.ID != keep {
				out.stale = append(out.stale, q.ID)
			}
			continue
		}

		if f := v.Fields(); removesAdmin(f) && !removing[[2]string{v.Author(), f.Target}] {
			removing[[2]string{v.Author(), f.Target}] = true
			continue
		}
		bySigner[v.Author()]++
		total++
	}

	free := func(signer string) bool {
		if total >= MaxRaisedRequests {
			return false
		}
		if bySigner[signer] < MaxRaisedPerSigner {
			return true
		}
		reserved := 0
		for _, a := range st.Admins {
			if a != signer && a != r.m.ID && bySigner[a] < MaxRaisedPerSigner {
				reserved += MaxRaisedPerSigner - bySigner[a]
			}
		}
		return total+reserved < MaxRaisedRequests
	}
	if len(cands) == 0 {
		return out, nil
	}
	all, err := r.m.st.SecondingRequests(ctx, rl.id, false)
	if err != nil {
		return out, err
	}
	for _, q := range all {

		if q.State != store.RequestFailed || q.Reason != ReasonNotWaiting {
			asked[q.Seconds] = true
		}
	}
	type order struct {
		removal bool
		batch   int64
		pos     int
		id      string
	}
	orderOf := func(id string) order {
		o := order{removal: removesAdmin(look(id).Fields()), batch: math.MaxInt64, pos: math.MaxInt, id: id}
		if row, ok := rl.state[id]; ok {
			o.batch, o.pos = row.Batch, row.Pos
		} else if p, ok := fresh[id]; ok {
			o.pos = p
		}
		return o
	}
	keys := make(map[string]order, len(cands))
	for _, id := range cands {
		keys[id] = orderOf(id)
	}
	sort.Slice(cands, func(i, j int) bool {
		a, b := keys[cands[i]], keys[cands[j]]
		switch {
		case a.removal != b.removal:
			return a.removal
		case a.batch != b.batch:
			return a.batch < b.batch
		case a.pos != b.pos:
			return a.pos < b.pos
		}
		return a.id < b.id
	})
	for _, id := range cands {
		if asked[id] {
			continue
		}
		v := look(id)
		f, signer := v.Fields(), v.Author()
		if k := [2]string{signer, f.Target}; removesAdmin(f) && !removing[k] {
			removing[k] = true
		} else if !free(signer) {
			continue
		} else {
			bySigner[signer]++
			total++
		}
		asked[id] = true
		q := store.Request{ID: r.newID(), Kind: string(f.Kind), Room: rl.id, Node: f.Target, Name: f.Name,
			Seconds: id, Action: actionOf(st, string(f.Kind), f.Target), Created: r.m.now(), State: store.RequestPending}
		if q.Action == ActionAdmitAdmin {
			q.History = f.History
		}
		q.Role = roleOf(q.Action)
		out.reqs = append(out.reqs, q)
	}
	return out, nil
}

func (r *Rooms) raiseWaiting(ctx context.Context, rl *roomLog) error {
	x, err := r.raise(ctx, rl, rl.st, rl.lookup(nil), nil, "")
	if err == nil && (len(x.reqs) > 0 || len(x.stale) > 0) {
		_, err = r.m.st.ApplyLog(ctx, store.LogBatch{Room: rl.id, Gen: rl.gen, Now: r.m.now(), Requests: x.reqs,
			Fail: x.stale, FailReason: ReasonNotWaiting})
		if err == nil {
			r.m.wakes.touch(rl.id)
		}
	}
	rl.raiseDue = err != nil
	return err
}
