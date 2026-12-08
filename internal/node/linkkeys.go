package node

import (
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
)

// The two lookups the inspectable link's server needs before it verifies
// a request (PROTOCOL 11.5 steps 4 and 6): which key a node id
// signs with, and whether that node is a member now. They are split on
// purpose: a key some log holds, a former member's
// too, may verify a signature, but only current membership puts a
// requester in the member class of the link's pre-auth limits.

// KeyOf is the composite key of node as some held room's log carries it,
// or this machine's own; nil if no log here names node. It is historical:
// a key stays while an entry that carries it is kept, whatever that
// node's membership now. An entry's key always hashes to its node (core),
// so a key found here is that node's and no other's. A map lookup, under
// a leaf lock; it never waits for the rooms lock.
func (r *Rooms) KeyOf(node string) *core.PublicKey {
	r.kmu.Lock()
	defer r.kmu.Unlock()
	if k := r.keys[node]; k != nil {
		return k
	}
	if node == r.m.ID {
		return r.m.key.Public()
	}
	return nil
}

// IsCurrentMember reports whether node is, now, a member of a room held
// here, as last published (State); never this machine itself. A former
// member, or a node only some log names, is not.
func (r *Rooms) IsCurrentMember(node string) bool {
	r.smu.Lock()
	defer r.smu.Unlock()
	return r.current[node]
}

// addKeys indexes the keys of rl's kept entries for KeyOf. The caller
// holds mu, or is opening the rooms.
func (r *Rooms) addKeys(rl *roomLog) {
	r.kmu.Lock()
	defer r.kmu.Unlock()
	r.ensureKeys()
	for _, v := range rl.ents {
		r.keys.Add(v.Key())
	}
}

// addKey indexes the key of one entry just kept.
func (r *Rooms) addKey(v *core.VerifiedEntry) {
	if v == nil {
		return
	}
	r.kmu.Lock()
	defer r.kmu.Unlock()
	r.ensureKeys()
	r.keys.Add(v.Key())
}

// rebuildKeys indexes the keys of every held room again, after one was
// dropped (left, or set aside). The caller holds mu.
func (r *Rooms) rebuildKeys() {
	ks := core.KeySet{}
	ks.Add(r.m.key.Public())
	for _, rl := range r.rooms {
		for _, v := range rl.ents {
			ks.Add(v.Key())
		}
	}
	r.kmu.Lock()
	r.keys = ks
	r.kmu.Unlock()
}

// ensureKeys makes the index, with this machine's key. Under kmu.
func (r *Rooms) ensureKeys() {
	if r.keys == nil {
		r.keys = core.KeySet{}
		r.keys.Add(r.m.key.Public())
	}
}

// currentMembers is the set of node ids that are members of some room in
// states, self left out.
func currentMembers(states map[string]members.State, self string) map[string]bool {
	out := map[string]bool{}
	for _, st := range states {
		for _, n := range st.Members {
			if n != self {
				out[n] = true
			}
		}
	}
	return out
}
