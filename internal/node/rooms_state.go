package node

import (
	"context"
	"maps"
	"runtime"
	"slices"
	"sort"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

func (r *Rooms) load(ctx context.Context, lr store.LogRoom) (*roomLog, error) {
	rows, err := r.m.st.Log(ctx, lr.ID)
	if err != nil {
		return nil, err
	}
	rl := &roomLog{id: lr.ID, label: lr.Label, createID: lr.CreateID, gen: lr.Gen,
		ents: map[string]*core.VerifiedEntry{}, state: map[string]store.LogRow{}}
	parsed := make([]*core.Entry, len(rows))
	for i, row := range rows {

		e, err := core.StoredEntryFromParts(row.Header, row.Sig)
		if err != nil {
			return nil, faultf("stored entry %s does not parse: %s", short(row.ID), refusalCode(err))
		}
		parsed[i] = e
	}
	keys := r.keysOf(nil, parsed...)
	verified := make([]*core.VerifiedEntry, len(rows))
	jobs := make([]func(), len(rows))
	for i := range rows {
		jobs[i] = func() { verified[i], _ = parsed[i].Verified(keys) }
	}
	n := runtime.GOMAXPROCS(0) - 1
	if err := (&verifyHelpers{most: n, each: n}).run("", jobs, ctx.Err); err != nil {
		return nil, err
	}
	for i, row := range rows {
		v := verified[i]
		if v == nil {
			return nil, faultf("stored entry %s does not verify", short(row.ID))
		}
		row.Header, row.Sig = nil, nil
		rl.ents[v.ID()], rl.state[v.ID()] = v, row
	}
	if err := r.replay(rl); err != nil {
		return nil, err
	}
	return rl, nil
}

func (r *Rooms) replay(rl *roomLog) error {
	mach, final, err := rl.decideKept(nil, nil)
	if err != nil {
		return err
	}
	reasons := map[string]string{}
	for id, row := range rl.state {
		x := final[id]
		if string(x.Disposition) != row.State {
			return faultf("replay decided entry %s as %q, stored %q", short(id), x.Disposition, row.State)
		}
		if x.Reason != row.Reason {
			reasons[id] = x.Reason
		}
	}
	for id, reason := range reasons {
		row := rl.state[id]
		row.Reason = reason
		rl.state[id] = row
	}
	rl.mach = mach
	rl.st = mach.State()
	rl.perm = r.permKey(rl.st)
	rl.cache = r.memberCache(rl.st, rl.lookup(nil))
	r.setFrontier(rl)
	return nil
}

func (rl *roomLog) decideKept(skip map[string]bool, extra []*core.VerifiedEntry) (*members.Machine, map[string]members.Result, error) {
	ids := sortedIDs(rl.state)
	sort.SliceStable(ids, func(i, j int) bool {
		a, b := rl.state[ids[i]], rl.state[ids[j]]
		if a.Batch != b.Batch {
			return a.Batch < b.Batch
		}
		return a.Pos < b.Pos
	})
	root := rl.ents[rl.createID]
	if root == nil || rl.state[rl.createID].Batch != 0 {
		return nil, nil, faultf("log does not start with the pinned create")
	}
	mach, err := members.NewMachine(root)
	if err != nil {
		return nil, nil, faultf("the pinned create: %v", err)
	}
	final := map[string]members.Result{rl.createID: {ID: rl.createID, Disposition: members.Accepted}}
	var batch []*core.VerifiedEntry
	flush := func() {
		for _, x := range mach.Receive(batch...) {
			final[x.ID] = x
		}
		batch = nil
	}
	cur := int64(0)
	for _, id := range ids {
		row := rl.state[id]
		if id == rl.createID || skip[id] {
			continue
		}
		if row.Batch != cur && len(batch) > 0 {
			flush()
		}
		cur = row.Batch
		batch = append(batch, rl.ents[id])
	}
	if len(batch) > 0 {
		flush()
	}
	for _, v := range extra {
		if !skip[v.ID()] {
			batch = append(batch, v)
		}
	}
	if len(batch) > 0 {
		flush()
	}
	return mach, final, nil
}

func (r *Rooms) settleDrops(rl *roomLog, batch []*core.VerifiedEntry, final map[string]members.Result) (map[string]members.Result, error) {
	skip := map[string]bool{}
	dropped := map[string]members.Result{}
	for id, x := range final {
		if x.Disposition == members.Dropped {
			skip[id], dropped[id] = true, x
		}
	}
	if len(skip) == 0 {
		return final, nil
	}
	for {
		var extra []*core.VerifiedEntry
		for _, v := range batch {
			if x, ok := final[v.ID()]; ok && x.Disposition != members.Dropped {
				extra = append(extra, v)
			}
		}
		mach, again, err := rl.decideKept(skip, extra)
		if err != nil {
			return nil, err
		}
		more := false
		for id, x := range again {
			if x.Disposition == members.Dropped && !skip[id] {
				skip[id], dropped[id], more = true, x, true
			}
		}
		if more {
			continue
		}
		out := map[string]members.Result{}
		for id := range final {
			if x, ok := again[id]; ok {
				out[id] = x
			}
		}
		for id, row := range rl.state {
			if x, ok := again[id]; ok && string(x.Disposition) != row.State {
				out[id] = x
			}
		}
		for id, x := range dropped {
			out[id] = x
		}
		rl.mach = mach
		return out, nil
	}
}

func (r *Rooms) setFrontier(rl *roomLog) {
	var f readFront
	p, ok := rl.st.Permissions[r.m.ID]
	if !ok && slices.Contains(rl.st.Admitted, r.m.ID) {
		p, ok = r.removedPermission(rl), true
	}
	if ok {
		f = readFront{From: readFrom(p, rl.lookup(nil)), All: p.All, perm: p}
	}
	r.fmu.Lock()
	defer r.fmu.Unlock()
	if len(f.From) == 0 {
		delete(r.fronts, rl.id)
	} else {
		r.fronts[rl.id] = f
	}
}

func (r *Rooms) removedPermission(rl *roomLog) members.Permission {
	var grants []string
	for _, id := range sortedIDs(rl.ents) {
		ef := rl.ents[id].Fields()
		if (ef.Kind == core.EntryAdd || ef.Kind == core.EntryAdmin) && ef.Target == r.m.ID && rl.st.Effects[id].Applied {
			grants = append(grants, id)
		}
	}
	return members.PermissionOf(grants, func(id string) (bool, map[string][]string) {
		f := rl.ents[id].Fields()
		return f.History, f.From
	})
}

func (r *Rooms) frontiers() map[string]readFront {
	r.fmu.Lock()
	defer r.fmu.Unlock()
	return maps.Clone(r.fronts)
}

func (r *Rooms) restore(rl *roomLog) {
	if err := r.replay(rl); err != nil {

		delete(r.rooms, rl.id)
		r.setState(rl.id, nil)
		r.fmu.Lock()
		delete(r.fronts, rl.id)
		r.fmu.Unlock()
		r.quarantine(rl.id, rl.label, err.Error())

		r.m.wakes.touch(rl.id)
		return
	}
	r.setState(rl.id, &rl.st)
}

func (rl *roomLog) lookup(fresh map[string]*core.VerifiedEntry) func(string) *core.VerifiedEntry {
	return func(id string) *core.VerifiedEntry {
		if v := rl.ents[id]; v != nil {
			return v
		}
		return fresh[id]
	}
}

func entryRow(v *core.VerifiedEntry) store.LogRow {
	return store.LogRow{ID: v.ID(), Author: v.Author(), Seq: v.Fields().Seq, Header: v.Header(), Sig: v.Sig()}
}
