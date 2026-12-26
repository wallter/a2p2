//go:build scale

package node

import "context"

// LoadLog takes the entries of a room as a join does. Package scale fills a
// room of its size with it, without signing requests for each member.
func (r *Rooms) LoadLog(ctx context.Context, room string, wires ...[]byte) ([]EntryResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.receiveJoinLocked(ctx, room, 0, r.m.ID, true, wires...)
}
