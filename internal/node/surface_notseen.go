package node

import (
	"context"
	"slices"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func (s *Surface) notSeenThere(ctx context.Context, room string, to []core.Addressee) []core.Addressee {
	var out []core.Addressee
	_ = s.m.st.View(ctx, func(rd *store.Reader) error {
		for _, a := range to {
			if a.Node == s.m.ID || a.Agent == HumanLabel {
				continue
			}
			wrote, err := rd.WroteAs(room, a.Agent)
			if err != nil {
				out = nil
				return err
			}
			if !slices.Contains(wrote, a.Node) {
				out = append(out, a)
			}
		}
		return nil
	})
	return out
}
