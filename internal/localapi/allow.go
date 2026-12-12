package localapi

import (
	"context"
	"errors"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

// Setup permissions (D98). A person gives, stops and dismisses one at a
// terminal (allow/offer, allow/setup, allow/stop, allow/dismiss); agents
// act under one with allow/net, allow/invite and allow/join, which refuse
// whatever no permission covers. They are calls of their own, not fields
// of net, room/invite and room/join: those carry a person's decision, and
// a daemon that does not know this feature must refuse, not obey.
type (
	AllowReq struct {
		Join     bool     `json:"join,omitempty"`
		Room     string   `json:"room,omitempty"`
		Machines []string `json:"machines,omitempty"` // full node ids
		Places   int      `json:"places,omitempty"`
		// Seconds is how long it lasts (allow/offer); Expires the date and
		// time the offer gave, and Text its text as the person was shown it
		// (allow/setup).
		Seconds int64  `json:"seconds,omitempty"`
		Expires string `json:"expires,omitempty"`
		Text    string `json:"text,omitempty"`
		Listen  string `json:"listen,omitempty"`
	}
	AllowOfferResp struct {
		Text    string `json:"text"`
		Expires string `json:"expires"`
	}
	// Permission is one permission with the record of its use.
	Permission struct {
		ID       string   `json:"id"`
		Kind     string   `json:"kind"` // room or join
		Room     string   `json:"room,omitempty"`
		Label    string   `json:"label,omitempty"`
		Machines []string `json:"machines,omitempty"`
		Places   int      `json:"places"`
		Used     int      `json:"used"`
		Created  string   `json:"created"`
		Expires  string   `json:"expires"`
		Ended    string   `json:"ended,omitempty"`
		Why      string   `json:"why,omitempty"`
		Open     bool     `json:"open"`
		// Rev is the state a dismissal names; New: something in the record
		// was not dismissed yet.
		Rev int64 `json:"rev"`
		New bool  `json:"new"`
		// Title and Lines are the record in words, names escaped.
		Title string   `json:"title"`
		Lines []string `json:"lines"`
	}
	PermissionsResp struct {
		Permissions []Permission `json:"permissions"`
	}
	AllowStopReq struct {
		ID string `json:"id,omitempty"` // empty: every open one
	}
	AllowDismissReq struct {
		ID  string `json:"id"`
		Rev int64  `json:"rev"`
	}
	// By is the label the caller gives for itself: recorded, proves
	// nothing.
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

// PermissionOf renders a permission.
func PermissionOf(v node.AllowanceView) Permission {
	return Permission{ID: v.ID, Kind: v.Kind, Room: v.Room, Label: v.RoomLabel, Machines: v.Machines, Places: v.Places, Used: v.Used,
		Created: Time(v.Created), Expires: Time(v.Expires), Ended: Time(v.Ended), Why: v.Why, Open: v.Open(), Rev: v.Rev, New: v.Shown(),
		Title: v.Title, Lines: v.Lines}
}

func permissionsOf(vs []node.AllowanceView) PermissionsResp {
	out := PermissionsResp{Permissions: []Permission{}}
	for _, v := range vs {
		out.Permissions = append(out.Permissions, PermissionOf(v))
	}
	return out
}

func (r AllowReq) ask() node.AllowAsk {
	return node.AllowAsk{Join: r.Join, Room: r.Room, Machines: r.Machines, Places: r.Places, Listen: r.Listen}
}

func allowRoutes(mux *route, s *node.Surface) {
	handle(mux, "allow/offer", func(ctx context.Context, r AllowReq) (AllowOfferResp, error) {
		// Compared in seconds: a larger number would overflow a Duration.
		if r.Seconds < 0 || r.Seconds > int64(node.AllowMax/time.Second) {
			return AllowOfferResp{}, userErr("a permission lasts at most 7 days")
		}
		ask := r.ask()
		ask.Lasts = time.Duration(r.Seconds) * time.Second
		o, err := s.OfferAllow(ctx, ask)
		return AllowOfferResp{Text: o.Text, Expires: Time(o.Allowance.Expires)}, err
	})
	handle(mux, "allow/setup", func(ctx context.Context, r AllowReq) (Permission, error) {
		expires, err := time.Parse(time.RFC3339, r.Expires)
		if err != nil {
			return Permission{}, userErr("name the date and time the offer gave")
		}
		v, err := s.GiveAllow(ctx, r.ask(), expires, r.Text)
		return PermissionOf(v), err
	})
	handle(mux, "allow/list", func(ctx context.Context, _ Empty) (PermissionsResp, error) {
		vs, err := s.Allowances(ctx)
		return permissionsOf(vs), err
	})
	handle(mux, "allow/stop", func(ctx context.Context, r AllowStopReq) (PermissionsResp, error) {
		vs, err := s.StopAllow(ctx, r.ID)
		return permissionsOf(vs), err
	})
	handle(mux, "allow/dismiss", func(ctx context.Context, r AllowDismissReq) (Empty, error) {
		return Empty{}, s.DismissAllow(ctx, r.ID, r.Rev)
	})
	handle(mux, "allow/net", func(ctx context.Context, r AllowNetReq) (NetResp, error) {
		n, err := s.AllowedNet(ctx, r.By, node.Network{State: r.State, Listen: r.Listen})
		return NetResp{Network: NetworkOf(n), Text: node.NetworkText(n), Applies: "now: the daemon applies it at once"}, err
	})
	handle(mux, "allow/invite", func(ctx context.Context, r AllowInviteReq) (InviteResp, error) {
		inv, err := s.AllowedInvite(ctx, r.By, r.Room)
		return InviteResp{Token: inv.Token, Expires: Time(inv.Expires), Room: inv.Room}, err
	})
	handle(mux, "allow/join", func(ctx context.Context, r AllowJoinReq) (AcceptResp, error) {
		wait, err := waitOf(r.WaitMS)
		if err != nil {
			return AcceptResp{}, err
		}
		o, err := s.AllowedJoin(ctx, r.By, r.Token, wait)
		var ref *node.JoinRefused
		if errors.As(err, &ref) {
			return AcceptResp{State: node.JoinStateRefused, Reason: ref.Code}, nil
		}
		return AcceptResp{State: o.State, Room: o.Room, Reason: o.Reason, Role: o.Role, History: o.History, Note: o.Note}, err
	})
}
