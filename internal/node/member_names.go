package node

import (
	"cmp"
	"context"
	"sync"
)

// adminNames are the names that the admins gave themselves in the invites used
// here. The log of a room names everybody but the machine that made the room.
type adminNames struct {
	mu   sync.Mutex
	name map[string]string
}

func (a *adminNames) load(ctx context.Context, m *Machine) error {
	names, err := m.st.AdminNames(ctx)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.name = names
	return err
}

func (a *adminNames) learn(node, name string) {
	if name == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.name[node] = name
}

func (a *adminNames) of(node string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.name[node]
}

// nameIn is the name of a member of the room, as its log or its invite has it,
// or "". r.mu is held.
func (r *Rooms) nameIn(rl *roomLog, node string) string {
	return cmp.Or(rl.cache[node].Name, r.admins.of(node))
}

// nameOf is the name of a machine in the first room that has one.
func (r *Rooms) nameOf(node string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range sortedIDs(r.rooms) {
		if name := r.rooms[id].cache[node].Name; name != "" {
			return name
		}
	}
	return r.admins.of(node)
}
