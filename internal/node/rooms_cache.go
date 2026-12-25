package node

import (
	"fmt"
	"slices"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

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

// lostMembers lists the members of old whose membership ended before now, also
// those that were admitted again since: then all the entries that make them
// members are others. The creator has none until the first removal.
func lostMembers(old, now members.State) (lost []string) {
	for _, n := range old.Members {
		was, is := old.Permissions[n].Grants, now.Permissions[n].Grants
		stayed := len(was)+len(is) == 0 || slices.ContainsFunc(was, func(id string) bool { return slices.Contains(is, id) })
		if !stayed || !slices.Contains(now.Members, n) {
			lost = append(lost, n)
		}
	}
	return lost
}

func cacheRows(c map[string]store.RoomMember) []store.RoomMember {
	out := make([]store.RoomMember, 0, len(c))
	for _, n := range sortedIDs(c) {
		out = append(out, c[n])
	}
	return out
}

func (r *Rooms) permKey(st members.State) string {
	p, ok := st.Permissions[r.m.ID]
	if !ok {
		return ""
	}
	return fmt.Sprintf("%v|%v|%v|%v", p.All, p.Closed, p.From, p.Grants)
}
