package node

// One room's membership state: loading and replaying it, the decisions
// a start makes over it, and the frontiers and restores around it.

import (
	"context"
	"maps"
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
		// Checked on receipt already: only its form and signature now, so
		// that a stricter receipt rule does not reject a stored log.
		e, err := core.StoredEntryFromParts(row.Header, row.Sig)
		if err != nil {
			return nil, faultf("stored entry %s does not parse: %s", short(row.ID), refusalCode(err))
		}
		parsed[i] = e
	}
	keys := r.keysOf(nil, parsed...)
	for i, row := range rows {
		v, err := parsed[i].Verified(keys)
		if err != nil {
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

// replay rebuilds rl's machine from its kept entries in their arrival
// batches, and the state derived from it. members.Machine is
// deterministic, so the replay decides every kept entry as it was decided
// before. Only the disposition is compared: a different disposition is
// reported as an error (a loadFault) rather than adopted. A reason is an
// explanation, and its wording may change between versions: the reason
// the replay gives is kept in memory, and the stored text stays as it is
// until the entry's disposition next changes, so that this never stops
// an older version opening the database (a schema migration still does).
// It uses nothing but memory: it cannot be cancelled.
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

// decideKept decides rl's kept entries again in a new machine, as a start
// does: the stored rows in their batches and positions, leaving out the
// ids in skip, then extra, the entries a batch being stored would keep, as
// one more batch.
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

// settleDrops makes a batch that drops entries decide what a start will
// decide from the rows it leaves. The machine decided the others while
// the dropped ones were there (a refused entry, released when its fork
// settled, waits for a parent and is dropped over the held bound while
// what depends on it stays refused), but a dropped entry leaves the log,
// so a start would decide them without it and set the room aside. So the
// room's kept entries and the batch's are decided again in a new machine
// without the dropped ones, as many times as that drops more, and that
// machine and its decisions replace the batch's. It returns the results
// to store: final's ids, every id whose disposition the new machine
// changes, and the dropped ones. It changes rl.mach; the caller restores
// rl if the batch is not stored.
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

// setFrontier publishes rl's reading frontier for Machine.fronts.
//
// Removed, this machine keeps reading by the grants that admitted it
// (removedPermission): what it held back waiting for a head stays held
// back, and is decided when the head arrives, as for a member.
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

// removedPermission is the permission of this machine, no longer a
// member, from every applied grant that targets it: the union of their
// heads, the more restrictive (members.permissionOf for one period).
func (r *Rooms) removedPermission(rl *roomLog) members.Permission {
	var grants []string
	for _, id := range sortedIDs(rl.ents) {
		ef := rl.ents[id].Fields()
		if (ef.Kind == core.EntryAdd || ef.Kind == core.EntryAdmin) && ef.Target == r.m.ID && rl.st.Effects[id].Applied {
			grants = append(grants, id)
		}
	}
	p := members.Permission{Grants: grants, All: len(grants) > 0, Closed: len(grants) == 0}
	for _, g := range grants {
		ef := rl.ents[g].Fields()
		if ef.History {
			continue
		}
		p.All = false
		for a, ids := range ef.From {
			if p.From == nil {
				p.From = map[string][]string{}
			}
			for _, id := range ids {
				if !slices.Contains(p.From[a], id) {
					p.From[a] = append(p.From[a], id)
				}
			}
		}
	}
	return p
}

// frontiers returns every room's reading frontier; the maps are replaced,
// never changed, so the caller may keep them.
func (r *Rooms) frontiers() map[string]readFront {
	r.fmu.Lock()
	defer r.fmu.Unlock()
	return maps.Clone(r.fronts)
}

// restore puts rl's machine back to exactly what the store holds, after
// a batch that was not committed changed it. The store, and rl's maps,
// were not changed, so this is a replay from memory.
func (r *Rooms) restore(rl *roomLog) {
	if err := r.replay(rl); err != nil {
		// Only a non-deterministic machine gets here. The room is set
		// aside, as at a start, and not served.
		delete(r.rooms, rl.id)
		r.rebuildKeys()
		r.setState(rl.id, nil)
		r.fmu.Lock()
		delete(r.fronts, rl.id)
		r.fmu.Unlock()
		r.quarantine(rl.id, rl.label, err.Error())
		// A waiting Inbox of the room looks again now: it is not read.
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
