package localapi

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/wire"
)

type (
	AllowReq struct {
		Join     bool     `json:"join,omitempty"`
		Room     string   `json:"room,omitempty"`
		Machines []string `json:"machines,omitempty"`
		Places   int      `json:"places,omitempty"`

		Seconds int64  `json:"seconds,omitempty"`
		Expires string `json:"expires,omitempty"`
		Text    string `json:"text,omitempty"`
		Listen  string `json:"listen,omitempty"`
	}
	AllowOfferResp struct {
		Text    string `json:"text"`
		Expires string `json:"expires"`
	}

	Permission struct {
		ID   string `json:"id"`
		Kind string `json:"kind"`
		Open bool   `json:"open"`

		Rev int64 `json:"rev"`
		New bool  `json:"new"`

		Title string   `json:"title"`
		Lines []string `json:"lines"`

		Computer string `json:"computer,omitempty"` // of kind computer: its full id
	}
	PermissionsResp struct {
		Permissions []Permission `json:"permissions"`
	}
	AllowStopReq struct {
		ID string `json:"id,omitempty"`
	}
	AllowDismissReq struct {
		ID  string `json:"id"`
		Rev int64  `json:"rev"`
	}

	AllowNetReq struct {
		By     string `json:"by,omitempty"`
		State  string `json:"state,omitempty"`
		Listen string `json:"listen,omitempty"`
	}
	AllowInviteReq struct {
		By   string `json:"by,omitempty"`
		Room string `json:"room"`
	}
	AllowJoinReq struct {
		By     string `json:"by,omitempty"`
		Token  string `json:"token"`
		WaitMS int64  `json:"wait_ms,omitempty"`
	}
)

func PermissionOf(v node.AllowanceView) Permission {
	return Permission{ID: v.ID, Kind: v.Kind, Open: v.Open(), Rev: v.Rev, New: v.Shown(), Title: v.Title, Lines: v.Lines}
}

func permissionsOf(vs []node.AllowanceView) []Permission {
	out := make([]Permission, 0, len(vs))
	for _, v := range vs {
		out = append(out, PermissionOf(v))
	}
	return out
}

func (r AllowReq) ask() node.AllowAsk {
	return node.AllowAsk{Join: r.Join, Room: r.Room, Machines: r.Machines, Places: r.Places, Listen: r.Listen}
}

func allowRoutes(calls CallTable, s *node.Surface) {
	handle(calls, "allow/offer", func(ctx context.Context, r AllowReq) (AllowOfferResp, error) {

		if r.Seconds < 0 || r.Seconds > int64(node.AllowMax/time.Second) {
			return AllowOfferResp{}, userErr("a permission lasts at most 7 days")
		}
		ask := r.ask()
		ask.Lasts = time.Duration(r.Seconds) * time.Second
		o, err := s.OfferAllow(ctx, ask)
		return AllowOfferResp{Text: o.Text, Expires: Time(o.Allowance.Expires)}, err
	})
	handle(calls, "allow/setup", func(ctx context.Context, r AllowReq) (Permission, error) {
		expires, err := time.Parse(time.RFC3339, r.Expires)
		if err != nil {
			return Permission{}, userErr("name the date and time the offer gave")
		}
		v, err := s.GiveAllow(ctx, r.ask(), expires, r.Text)
		return PermissionOf(v), err
	})
	handle(calls, "allow/list", func(ctx context.Context, _ Empty) (PermissionsResp, error) {
		return permissions(ctx, s)
	})
	handle(calls, "allow/stop", func(ctx context.Context, r AllowStopReq) (PermissionsResp, error) {
		return stopPermissions(ctx, s, r.ID)
	})
	handle(calls, "allow/dismiss", func(ctx context.Context, r AllowDismissReq) (Empty, error) {
		if strings.HasPrefix(r.ID, node.GrantPrefix) {
			return Empty{}, s.DismissGrant(ctx, r.ID, r.Rev)
		}
		return Empty{}, s.DismissAllow(ctx, r.ID, r.Rev)
	})
	handle(calls, "allow/net", func(ctx context.Context, r AllowNetReq) (NetResp, error) {
		n, err := s.AllowedNet(ctx, r.By, node.Network{State: r.State, Listen: r.Listen})
		return NetResp{Network: NetworkOf(n)}, err
	})
	handle(calls, "allow/invite", func(ctx context.Context, r AllowInviteReq) (InviteResp, error) {
		inv, err := s.AllowedInvite(ctx, r.By, r.Room)
		return InviteResp{Token: inv.Token, Expires: Time(inv.Expires), Room: inv.Room}, err
	})
	handle(calls, "allow/join", func(ctx context.Context, r AllowJoinReq) (AcceptResp, error) {
		wait, err := waitOf(r.WaitMS)
		if err != nil {
			return AcceptResp{}, err
		}
		o, err := s.AllowedJoin(ctx, r.By, r.Token, wait)
		var ref *node.JoinRefused
		if errors.As(err, &ref) {
			return AcceptResp{State: wire.JoinStateRefused, Reason: ref.Code}, nil
		}
		return AcceptResp{State: o.State, Room: o.Room, Reason: o.Reason, Role: o.Role, Note: o.Note}, err
	})
}
