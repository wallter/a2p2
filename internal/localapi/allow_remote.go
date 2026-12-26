package localapi

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/grants"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// AllowRemoteReq asks for the offer of a grant (Seconds) or, with the Expires
// and Text of that offer, gives it.
type AllowRemoteReq struct {
	Computer string   `json:"computer,omitempty"`
	Code     string   `json:"code,omitempty"` // of a device, in place of computer
	May      []string `json:"may"`
	Seconds  int64    `json:"seconds,omitempty"`
	Expires  string   `json:"expires,omitempty"`
	Text     string   `json:"text,omitempty"`
}

func grantOf(g grants.View) Permission {
	p := Permission{ID: g.ID, Kind: g.Kind, Open: g.Open(), Rev: g.Rev, New: g.Shown(), Title: g.Title, Lines: g.Lines}
	if g.Kind == store.GrantComputer { // what a device has in its place is the hash of its secret
		p.Computer = g.Who
	}
	return p
}

func grantsOf(gs []grants.View) []Permission {
	out := make([]Permission, 0, len(gs))
	for _, g := range gs {
		out = append(out, grantOf(g))
	}
	return out
}

func remoteRoutes(calls CallTable, s *node.Surface) {
	handle(calls, "allow/remote/offer", func(ctx context.Context, r AllowRemoteReq) (AllowOfferResp, error) {
		if r.Seconds < 0 || r.Seconds > int64(grants.MaxTime/time.Second) {
			return AllowOfferResp{}, userErr("a permission for another computer or a device lasts at most 365 days")
		}
		until, text, err := s.Grants().Offer(ctx, grants.Ask{Computer: r.Computer, Code: r.Code, May: r.May, Lasts: time.Duration(r.Seconds) * time.Second})
		return AllowOfferResp{Text: text, Expires: Time(until)}, err
	})
	handle(calls, "allow/remote", func(ctx context.Context, r AllowRemoteReq) (Permission, error) {
		until, err := time.Parse(time.RFC3339, r.Expires)
		if err != nil {
			return Permission{}, userErr("name the date and time the offer gave")
		}
		g, err := s.Grants().Give(ctx, grants.Ask{Computer: r.Computer, Code: r.Code, May: r.May}, until, r.Text)
		return grantOf(g), err
	})
	handle(calls, "remote/log", func(ctx context.Context, _ Empty) (RemoteLogResp, error) { return remoteLog(ctx, s) })
}

// permissions lists the grants of other computers and devices and then the setup permissions.
func permissions(ctx context.Context, s *node.Surface) (PermissionsResp, error) {
	gs, err := s.Grants().List(ctx)
	if err != nil {
		return PermissionsResp{}, err
	}
	vs, err := s.Allowances(ctx)
	return PermissionsResp{Permissions: append(grantsOf(gs), permissionsOf(vs)...)}, err
}

// stopPermissions ends the one with that id, or every open one of both kinds.
// It also returns those of them that ended before and that the person has not
// read, and marks them as read.
func stopPermissions(ctx context.Context, s *node.Surface, id string) (PermissionsResp, error) {
	all, err := permissions(ctx, s)
	if err != nil {
		return PermissionsResp{}, err
	}
	var before []Permission
	for _, p := range all.Permissions {
		if p.New && !p.Open && (id == "" || p.ID == id) {
			if err := dismissPermission(ctx, s, p.ID, p.Rev); err != nil {
				return PermissionsResp{}, err
			}
			before = append(before, p)
		}
	}
	gs, err := s.Grants().Stop(ctx, id)
	if err != nil {
		return PermissionsResp{}, err
	}
	vs, err := s.StopAllow(ctx, id)
	if ue, ok := node.AsUserError(err); ok && len(gs)+len(before) > 0 && ue.Code == node.ErrorNotFound {
		err = nil
	}
	return PermissionsResp{Permissions: slices.Concat(grantsOf(gs), permissionsOf(vs), before)}, err
}

func dismissPermission(ctx context.Context, s *node.Surface, id string, rev int64) error {
	if strings.HasPrefix(id, grants.IDPrefix) {
		return s.Grants().Dismiss(ctx, id, rev)
	}
	return s.DismissAllow(ctx, id, rev)
}
