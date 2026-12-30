package localapi

import (
	"context"
	"errors"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/wire"
)

type PairReq struct {
	Computer string `json:"computer"`
	Text     string `json:"text,omitempty"`
}

type PairOfferResp struct {
	Text string `json:"text"`
}

type ShareRoomReq struct {
	By       string `json:"by"`
	Room     string `json:"room"`
	Computer string `json:"computer"`
}

type ShareRoomResp struct {
	Reference string `json:"reference"`
}

type AcceptRoomReq struct {
	By        string `json:"by"`
	Reference string `json:"reference"`
	WaitMS    int64  `json:"wait_ms,omitempty"`
}

func pairRoutes(calls CallTable, s *node.Surface) {
	handle(calls, "allow/pair/offer", func(ctx context.Context, r PairReq) (PairOfferResp, error) {
		text, err := s.OfferPair(ctx, r.Computer)
		return PairOfferResp{Text: text}, err
	})
	handle(calls, "allow/pair", func(ctx context.Context, r PairReq) (Permission, error) {
		v, err := s.GivePair(ctx, r.Computer, r.Text)
		return PermissionOf(v), err
	})
	handle(calls, "room/share", func(ctx context.Context, r ShareRoomReq) (ShareRoomResp, error) {
		ref, err := s.ShareRoom(ctx, r.By, r.Room, r.Computer)
		return ShareRoomResp{Reference: ref}, err
	})
	handle(calls, "room/accept", func(ctx context.Context, r AcceptRoomReq) (AcceptResp, error) {
		wait, err := waitOf(r.WaitMS)
		if err != nil {
			return AcceptResp{}, err
		}
		o, err := s.AcceptRoom(ctx, r.By, r.Reference, wait)
		var refused *node.JoinRefused
		if errors.As(err, &refused) {
			return AcceptResp{State: wire.JoinStateRefused, Reason: refused.Code}, nil
		}
		return acceptOf(o), err
	})
}
