package localapi

import (
	"context"

	"github.com/wallter/a2p2/internal/node"
)

// Relay labels (D95): the person's answers relayed from elsewhere, by a
// program of theirs. a2p2 relay add and remove call these at a terminal,
// outside an agent's shell; no MCP tool reaches them.
type (
	RelayReq struct {
		Label string `json:"label"`
	}
	Relay struct {
		Label string `json:"label"`
		Added string `json:"added"`
	}
	RelayResp struct {
		Relay
		// Already: the label was reserved before and keeps its first time.
		Already bool `json:"already,omitempty"`
	}
	RelaysResp struct {
		Relays []Relay `json:"relays"`
	}
)

func relayRoutes(mux *route, s *node.Surface) {
	handle(mux, "relay_add", func(ctx context.Context, r RelayReq) (RelayResp, error) {
		x, already, err := s.AddRelay(ctx, r.Label)
		return RelayResp{Relay: Relay{Label: x.Label, Added: Time(x.Added)}, Already: already}, err
	})
	handle(mux, "relay_remove", func(ctx context.Context, r RelayReq) (Empty, error) {
		return Empty{}, s.RemoveRelay(ctx, r.Label)
	})
	handle(mux, "relays", func(ctx context.Context, _ Empty) (RelaysResp, error) {
		rs, err := s.Relays(ctx)
		out := RelaysResp{Relays: []Relay{}}
		for _, x := range rs {
			out.Relays = append(out.Relays, Relay{Label: x.Label, Added: Time(x.Added)})
		}
		return out, err
	})
}
