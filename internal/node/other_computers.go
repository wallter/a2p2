package node

import "github.com/wallter/a2p2/internal/remote"

// OtherComputers lists the computers that share a room with this one, by the
// names they gave themselves.
func (s *Surface) OtherComputers() []remote.Known {
	var out []remote.Known
	for _, id := range s.r.OtherMembers() {
		out = append(out, remote.Known{ID: id, Name: s.r.nameOf(id)})
	}
	return out
}
