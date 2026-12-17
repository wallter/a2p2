package node

import (
	"context"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

func (m *Machine) ownKeys() core.Keys {
	ks := core.KeySet{}
	ks.Add(m.key.Public())
	return ks.Lookup
}

func (r *Rooms) keysOf(rl *roomLog, extra ...*core.Entry) core.Keys {
	ks := core.KeySet{}
	ks.Add(r.m.key.Public())
	if rl != nil {
		for _, e := range rl.ents {
			ks.Add(e.Key())
		}
	}
	for _, e := range extra {
		if e != nil {
			ks.Add(e.Key())
		}
	}
	return ks.Lookup
}

func (r *Rooms) invitedKey(ctx context.Context, q store.Request) *core.PublicKey {
	inv, err := r.m.st.InviteByRequest(ctx, q.ID)
	if err != nil || len(inv.BoundPub) == 0 || inv.BoundKey != q.Node {
		return nil
	}
	k, err := core.ParsePublicKey(inv.BoundPub)
	if err != nil || k.NodeID() != q.Node {
		return nil
	}
	return k
}

func (r *Rooms) keyFor(ctx context.Context, rl *roomLog, q store.Request, before []*core.VerifiedEntry) *core.PublicKey {
	node := q.Node
	if k := r.keysOf(rl)(node); k != nil {
		return k
	}
	for _, v := range before {
		if k := v.Key(); k != nil && k.NodeID() == node {
			return k
		}
	}
	if k := r.invitedKey(ctx, q); k != nil {
		return k
	}
	if r.testKey != nil {
		return r.testKey(node)
	}
	return nil
}

func (r *Rooms) retainedKeys(rl *roomLog, batch []*core.VerifiedEntry, final map[string]members.Result) core.KeySet {
	ks := core.KeySet{}
	ks.Add(r.m.key.Public())
	for id, e := range rl.ents {
		if x, ok := final[id]; ok && !keptDisposition(x.Disposition) {
			continue
		}
		ks.Add(e.Key())
	}
	for _, v := range batch {
		if x, ok := final[v.ID()]; ok && keptDisposition(x.Disposition) {
			ks.Add(v.Key())
		}
	}
	return ks
}

func (r *Rooms) unkeyed(rl *roomLog, batch []*core.VerifiedEntry, final map[string]members.Result, ks core.KeySet) []string {
	var out []string
	check := func(id string, v *core.VerifiedEntry) {
		if v.Fields().Kind != core.EntryCreate && ks.Lookup(v.Author()) == nil {
			out = append(out, id)
		}
	}
	for _, id := range sortedIDs(rl.ents) {
		if x, ok := final[id]; ok && !keptDisposition(x.Disposition) {
			continue
		}
		check(id, rl.ents[id])
	}
	for _, v := range batch {
		if x, ok := final[v.ID()]; ok && keptDisposition(x.Disposition) {
			if _, old := rl.ents[v.ID()]; !old {
				check(v.ID(), v)
			}
		}
	}
	return out
}

func (r *Rooms) stagedKeys(rl *roomLog, b *store.LogBatch, byID map[string]*core.VerifiedEntry) core.Keys {
	if b == nil {
		return r.keysOf(rl)
	}
	gone := map[string]bool{}
	for _, id := range b.Gone {
		gone[id] = true
	}
	ks := core.KeySet{}
	ks.Add(r.m.key.Public())
	for id, e := range rl.ents {
		if !gone[id] {
			ks.Add(e.Key())
		}
	}
	for _, row := range b.New {
		if v := byID[row.ID]; v != nil {
			ks.Add(v.Key())
		}
	}
	return ks.Lookup
}
