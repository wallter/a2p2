package node

import (
	"context"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

// Keys for signature checks (PROTOCOL section 3, "Keys"). A machine's
// composite public key travels in the room log: the create entry carries
// the creator's, and every add and admin entry the target's, each checked
// by core to hash to its node id. So a key found in any entry, even one
// not yet verified, can only be that node's key, and the lookup below
// trusts it for that node alone.
//
// Stage 1 builds the lookup from the entries in memory each time it is
// needed; a persistent table is left to stage 2 (D75, open items).

// ownKeys is the lookup that knows this machine's key only: for what it
// signs itself.
func (m *Machine) ownKeys() core.Keys {
	ks := core.KeySet{}
	ks.Add(m.key.Public())
	return ks.Lookup
}

// keysOf is the lookup of room log rl: this machine's key, the keys rl's
// kept entries carry, and those of extra (entries of the batch being
// checked, which may carry the key of an author signing later in it).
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

// maxLearned bounds the keys given to LearnKey; past it a new key is
// not kept. Nothing a peer sends reaches LearnKey (D78): a joiner's key is
// kept with the invite it opened (store.Invite.BoundPub), one per invite.
// A variable so tests can lower it.
var maxLearned = 4096

// LearnKey keeps a composite key for the node id it hashes to (PROTOCOL
// section 3, keys), for a grant this machine may sign for a machine it
// has seen in no log and no invite: tests, and tools that admit without
// the join exchange. The set is never emptied; once full, new keys are
// refused and the key must come through an invite.
func (r *Rooms) LearnKey(k *core.PublicKey) {
	if k == nil {
		return
	}
	r.lmu.Lock()
	defer r.lmu.Unlock()
	if r.learned == nil {
		r.learned = core.KeySet{}
	}
	if len(r.learned) >= maxLearned && r.learned[k.NodeID()] == nil {
		return
	}
	r.learned.Add(k)
}

// invitedKey is the key of request q's target as the invite that raised q
// stored it: the key the joiner proved when it opened and accepted the
// invite, kept in the same transaction as the accept, so it survives a
// restart (D78). nil if q was not raised by an invite or none is stored.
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

// keyFor is the key of q's target for a grant this machine signs: from
// the room's log, the entries signed before it under the same approval,
// the invite that raised q, or LearnKey; nil if none.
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
	r.lmu.Lock()
	defer r.lmu.Unlock()
	return r.learned[node]
}

// retainedKeys is the key set of the log a decided batch leaves: this
// machine's key and the keys carried by rl's kept entries that final does
// not take out of the log, and by the batch's entries final keeps. It is
// what a start will build from the stored rows (load), so an entry it
// cannot verify must not be kept (unkeyed).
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

// unkeyed returns the entries, kept before or kept by this batch, whose
// author's key ks lacks: an entry rejected in the same batch was the only
// one carrying it, or the only kept one carrying it leaves the log. Kept,
// such an entry would fail its signature check at the next start and set
// the room aside.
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

// stagedKeys is the key lookup of the log as batch b leaves it, for
// checking records placed in the same transaction: a record whose author's
// grant is in b is verified under the key that grant carries.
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
