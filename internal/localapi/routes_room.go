package localapi

import (
	"context"
	"errors"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func roomRoutes(calls CallTable, s *node.Surface) {
	handle(calls, "room/files", func(ctx context.Context, r RoomFilesReq) (RoomFiles, error) {
		if r.Ask != nil {
			if r.Mode != "" {
				return RoomFiles{}, &node.UserError{Code: node.ErrorInvalid, Msg: "set mode or ask, not both at once"}
			}
			v, err := s.AskBeforeFiles(ctx, r.Room, *r.Ask)
			return RoomFilesOf(v), err
		}
		v, err := s.RoomFiles(ctx, r.Room, r.Mode)
		return RoomFilesOf(v), err
	})
	handle(calls, "room/create", func(ctx context.Context, r RoomReq) (Room, error) {
		info, err := s.CreateRoom(ctx, r.Room)
		return RoomOf(info), err
	})
	handle(calls, "room/invite", func(ctx context.Context, r InviteReq) (InviteResp, error) {
		invite, made := s.InviteMaking, false
		if !r.Make {
			invite = func(ctx context.Context, room, role string, history bool) (node.Invitation, bool, error) {
				inv, err := s.Invite(ctx, room, role, history)
				return inv, false, err
			}
		}
		inv, made, err := invite(ctx, r.Room, r.Role, r.History)
		return InviteResp{Token: inv.Token, Expires: Time(inv.Expires), Room: inv.Room, Made: made}, err
	})
	handle(calls, "room/invite/state", func(ctx context.Context, r JoinReq) (InviteFate, error) {
		f, err := s.InviteFate(ctx, r.Token)
		return InviteFate{Request: f.Request, State: f.State, Reason: f.Reason}, err
	})
	handle(calls, "room/join", func(ctx context.Context, r JoinReq) (PreviewResp, error) {
		p, err := s.JoinPreview(ctx, r.Token)
		var ref *node.JoinRefused
		if errors.As(err, &ref) {
			code := node.ErrorNotAllowed
			if ref.Code == wire.CodeRateLimited {
				code = node.ErrorRateLimited
			}
			err = &node.UserError{Msg: ref.Error(), Code: code}
		}
		return PreviewOf(p), err
	})
	handle(calls, "room/join/accept", func(ctx context.Context, r AcceptReq) (AcceptResp, error) {
		wait, err := waitOf(r.WaitMS)
		if err != nil {
			return AcceptResp{}, err
		}
		o, err := s.JoinAccept(ctx, r.Token, r.Preview, wait)
		var ref *node.JoinRefused
		if errors.As(err, &ref) {
			return AcceptResp{State: wire.JoinStateRefused, Reason: ref.Code}, nil
		}
		return acceptOf(o), err
	})
	change := func(fn func(context.Context, string, string) (store.Request, error)) func(context.Context, MemberReq) (ChangeResp, error) {
		return func(ctx context.Context, r MemberReq) (ChangeResp, error) {
			q, err := fn(ctx, r.Room, r.Node)
			if err != nil {
				return ChangeResp{}, err
			}
			v, err := s.Describe(ctx, q)
			return ChangeResp{Request: q.ID, Terms: RequestOf(v)}, err
		}
	}
	handle(calls, "room/admin", change(s.Admin))
	handle(calls, "room/remove", change(s.Remove))
	handle(calls, "room/leave", func(ctx context.Context, r LeaveReq) (Empty, error) {
		if r.Pending {
			return Empty{}, s.CancelJoin(ctx, r.Room)
		}
		return Empty{}, s.Leave(ctx, r.Room)
	})
	handle(calls, "room/list", func(ctx context.Context, r RoomListReq) (RoomsResp, error) { return roomList(ctx, s, r) })
}

func roomList(ctx context.Context, s *node.Surface, r RoomListReq) (RoomsResp, error) {
	rs, err := s.RoomList(ctx, r.Room)
	if err != nil {
		return RoomsResp{}, err
	}
	shared, err := s.SharedIDs(ctx)
	if err != nil {
		return RoomsResp{}, err
	}
	var writers map[string][]node.WriterView
	if r.Room != "" {
		writers, err = s.RoomWriters(ctx, rs)
		if err != nil {
			return RoomsResp{}, err
		}
	}
	out := roomsOf(rs)
	for i := range out {
		for k := range out[i].Members {
			out[i].Members[k].IDShared = shared[out[i].Members[k].Node]
		}
		for _, w := range writers[out[i].ID] {
			out[i].Agents = append(out[i].Agents, writerOf(w))
		}
	}
	return RoomsResp{out}, nil
}
