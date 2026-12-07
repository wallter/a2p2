package node

import "github.com/wallter/a2p2/internal/core"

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

// maxLearned bounds the keys learned from connections. Past it the set is
// emptied: a key is learned again at the next connection of its machine.
const maxLearned = 4096

// LearnKey keeps the composite key a verified TLS handshake proved, for the
// node id it hashes to (PROTOCOL section 3, keys): how an admin's machine
// learns the key of a joiner it has never seen in a log, to carry it in
// the add entry it signs. The peer layer calls it with peer.PeerKey of a
// join request's connection only; nothing in a request body is a key.
func (r *Rooms) LearnKey(k *core.PublicKey) {
	if k == nil {
		return
	}
	r.lmu.Lock()
	defer r.lmu.Unlock()
	if r.learned == nil || len(r.learned) >= maxLearned {
		r.learned = core.KeySet{}
	}
	r.learned.Add(k)
}

// keyFor is the key of node for a grant this machine signs: from the
// room's log, the entries signed before it under the same approval, or
// learned from a connection; nil if none.
func (r *Rooms) keyFor(rl *roomLog, node string, before []*core.VerifiedEntry) *core.PublicKey {
	if k := r.keysOf(rl)(node); k != nil {
		return k
	}
	for _, v := range before {
		if k := v.Key(); k != nil && k.NodeID() == node {
			return k
		}
	}
	r.lmu.Lock()
	defer r.lmu.Unlock()
	return r.learned[node]
}
