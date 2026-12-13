package node

// The member cache: every machine ever seen in a room's history, and
// the permission key of this machine's membership.

import (
	"fmt"
	"slices"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

// memberCache is the member cache for state st: every machine ever
// admitted, with whether it is a member and an admin now, and its name
// from the newest effective grant that named it.
func (r *Rooms) memberCache(st members.State, look func(string) *core.VerifiedEntry) map[string]store.RoomMember {
	names := map[string]string{}
	newest := map[string]int64{}
	for _, id := range sortedIDs(st.Effects) {
		v := look(id)
		if v == nil || !st.Effects[id].Applied {
			continue
		}
		f := v.Fields()
		if f.Name == "" {
			continue
		}
		if t := f.Created.UnixMilli(); t >= newest[f.Target] {
			names[f.Target], newest[f.Target] = f.Name, t
		}
	}
	out := map[string]store.RoomMember{}
	for _, n := range st.Admitted {
		out[n] = store.RoomMember{Node: n, Admitted: true, Member: slices.Contains(st.Members, n),
			Admin: slices.Contains(st.Admins, n), Name: names[n]}
	}
	return out
}

func cacheRows(c map[string]store.RoomMember) []store.RoomMember {
	out := make([]store.RoomMember, 0, len(c))
	for _, n := range sortedIDs(c) {
		out = append(out, c[n])
	}
	return out
}

// permKey identifies this machine's membership and history permission.
func (r *Rooms) permKey(st members.State) string {
	p, ok := st.Permissions[r.m.ID]
	if !ok {
		return ""
	}
	return fmt.Sprintf("%v|%v|%v|%v", p.All, p.Closed, p.From, p.Grants)
}
