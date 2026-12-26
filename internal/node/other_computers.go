package node

import (
	"context"
	"time"

	"github.com/wallter/a2p2/internal/remote"
	"github.com/wallter/a2p2/internal/store"
)

// HeardFrom is when the machine with this id last exchanged messages with this
// one, or zero.
func (s *Surface) HeardFrom(id string) (at time.Time) {
	_ = s.m.st.View(context.Background(), func(rd *store.Reader) error {
		heard, err := rd.LastHeard(id)
		at = heard[id]
		return err
	})
	return at
}

// OtherComputers lists the computers that share a room with this one, by the
// names they gave themselves.
func (s *Surface) OtherComputers() []remote.Known {
	var out []remote.Known
	for _, id := range s.r.OtherMembers() {
		out = append(out, remote.Known{ID: id, Name: s.r.nameOf(id)})
	}
	return out
}
