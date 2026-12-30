package node

import (
	"context"

	"github.com/wallter/a2p2/internal/store"
)

// PageDelivery is a summary for the local person's recent outgoing messages.
func (s *Surface) PageDelivery(ctx context.Context, room string) (map[string]string, error) {
	if room == "" {
		return nil, nil
	}
	id, err := s.ResolveRoom(ctx, room)
	if err != nil {
		return nil, err
	}
	var out map[string]string
	err = s.m.st.View(ctx, func(rd *store.Reader) error {
		var err error
		out, err = rd.RecentDelivery(id, s.m.ID, HumanLabel)
		return err
	})
	return out, err
}
