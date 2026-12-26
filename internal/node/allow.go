package node

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/store"
)

type AllowAsk struct {
	Join     bool
	Room     string
	Machines []string
	Places   int
	Lasts    time.Duration
	Listen   string
}

type AllowOffer struct {
	Allowance store.Allowance
	Text      string
}

func nodeID(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), "")) }

func (r *Rooms) soleAdmin(rl *roomLog) bool { return slices.Equal(rl.st.Admins, []string{r.m.ID}) }

func (r *Rooms) known(rl *roomLog, node string) bool {
	for _, v := range rl.ents {
		if v.Fields().Target == node {
			return true
		}
	}
	return slices.Contains(rl.st.Members, node)
}

func (s *Surface) OfferAllow(ctx context.Context, ask AllowAsk) (AllowOffer, error) {
	if ask.Lasts == 0 {
		ask.Lasts = AllowDefault
	}
	return s.offer(ctx, ask, s.m.now().Add(ask.Lasts))
}

func (s *Surface) offer(ctx context.Context, ask AllowAsk, expires time.Time) (AllowOffer, error) {
	now := s.m.now()
	a := store.Allowance{Kind: store.AllowRoom, Places: ask.Places, Created: now, Seen: now, Expires: time.UnixMilli(expires.UnixMilli()).UTC()}
	for _, m := range ask.Machines {
		a.Machines = append(a.Machines, nodeID(m))
	}
	if ask.Join {
		a.Kind = store.AllowJoin
	}
	if a.Places == 0 {
		a.Places = max(1, len(a.Machines))
	}
	if err := checkAllowTerms(allowTerms{a.Kind, a.Machines, a.Places, a.Expires.Sub(now)}, s.m.ID); err != nil {
		return AllowOffer{}, err
	}
	label := ""
	if !ask.Join {
		var err error
		if a.Room, label, err = s.allowRoom(ctx, ask.Room, a.Machines); err != nil {
			return AllowOffer{}, err
		}
	} else if ask.Room != "" {
		return AllowOffer{}, userErr("a permission to join names the admin's computer, not a room")
	}
	net, err := LoadNetwork(ctx, s.m.st)
	if err != nil {
		return AllowOffer{}, err
	}
	a.NetBase = net.Request
	switch {
	case net.State != NetworkOff && (ask.Join || net.State == NetworkOn):

	case net.State != NetworkOff:
		return AllowOffer{}, codedErr(ErrorNetworkingOff, "this computer only connects out, so no computer could reach it to join, and a "+
			"permission never replaces a networking decision; run a2p2 net on first")
	case ask.Join:
		a.Net = NetworkOutbound
	default:
		if err := CheckListen(ask.Listen); err != nil {
			return AllowOffer{}, err
		}
		a.Net, a.Listen = NetworkOn, ask.Listen
	}
	return AllowOffer{Allowance: a, Text: offerText(a, label, net)}, nil
}

func (s *Surface) allowRoom(ctx context.Context, room string, machines []string) (id, label string, err error) {
	if room == "" {
		return "", "", userErr("name the room")
	}
	if id, err = s.ResolveRoom(ctx, room); err != nil {
		return "", "", err
	}
	if id == s.local {
		return "", "", codedErr(ErrorNotAllowed, "the local room is this machine only; create a room to share: a2p2 room create LABEL")
	}
	r := s.r
	r.mu.Lock()
	defer r.mu.Unlock()
	rl, err := r.room(id)
	if err != nil {
		return "", "", err
	}
	if !r.soleAdmin(rl) {
		return "", "", codedErr(ErrorNotAllowed, "a permission is only for a room whose one admin is this computer: "+
			"with others, they could not see that no person looked")
	}
	for _, m := range machines {
		if r.known(rl, m) {
			return "", "", codedErr(ErrorNotAllowed, "computer %s is, or was, a member of the room; a person invites and confirms it", m)
		}
	}
	return id, r.ShownLabel(id, rl.label), nil
}

func (s *Surface) GiveAllow(ctx context.Context, ask AllowAsk, expires time.Time, shown string) (AllowanceView, error) {
	o, err := s.offer(ctx, ask, expires)
	if err != nil {
		return AllowanceView{}, err
	}
	changed := userErr("what the permission would allow changed since it was shown; run the command again")
	if o.Text != shown {
		return AllowanceView{}, changed
	}
	o.Allowance.ID = "p_" + strings.TrimPrefix(s.r.newID(), "q_")
	switch err := s.m.st.AddAllowance(ctx, o.Allowance); {
	case errors.Is(err, store.ErrNetChanged):
		return AllowanceView{}, changed
	case err != nil:
		return AllowanceView{}, err
	}
	apply, err := s.settle(ctx)
	if err != nil {
		return AllowanceView{}, err
	}
	defer apply()
	a, err := s.m.st.GetAllowance(ctx, o.Allowance.ID)
	if err != nil {
		return AllowanceView{}, err
	}
	slog.Warn("setup permission given (a2p2 allow setup)", "id", a.ID, "kind", a.Kind, "room", a.Room,
		"machines", a.Machines, "places", a.Places, "until", display.DateTime(a.Expires))
	return s.allowanceView(ctx, a)
}

func (s *Surface) Allowances(ctx context.Context) ([]AllowanceView, error) {
	if err := s.r.settleAllowances(ctx); err != nil {
		return nil, err
	}
	as, err := s.m.st.Allowances(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]AllowanceView, 0, len(as))
	for _, a := range as {
		v, err := s.allowanceView(ctx, a)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func (s *Surface) shownAllowances(ctx context.Context) ([]AllowanceView, error) {
	vs, err := s.Allowances(ctx)
	return slices.DeleteFunc(vs, func(v AllowanceView) bool { return !v.Open() && !v.Shown() }), err
}

func (s *Surface) StopAllow(ctx context.Context, id string) ([]AllowanceView, error) {
	as, err := s.m.st.StopAllowances(ctx, id, s.m.now())
	if err != nil {
		return nil, err
	}
	if len(as) == 0 {
		return nil, codedErr(ErrorNotFound, "no open permission; a2p2 allow list shows them")
	}
	apply, err := s.settle(ctx)
	if err != nil {
		return nil, err
	}
	defer apply()
	var out []AllowanceView
	for _, a := range as {
		slog.Warn("setup permission ended", "id", a.ID, "why", a.Why)
		if a, err = s.m.st.GetAllowance(ctx, a.ID); err != nil {
			return nil, err
		}
		v, err := s.allowanceView(ctx, a)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func (s *Surface) DismissAllow(ctx context.Context, id string, rev int64) error {
	err := s.m.st.DismissAllowance(ctx, id, rev)
	if errors.Is(err, store.ErrNotFound) {
		return codedErr(ErrorNotFound, "no such permission")
	}
	return err
}

func (s *Surface) SettleAllowances(ctx context.Context) error {
	apply, err := s.settle(ctx)
	if err == nil {
		apply()
	}
	return err
}

func (s *Surface) settle(ctx context.Context) (apply func(), err error) {
	apply = func() {}
	off, err := s.r.SettleNetwork(ctx)
	if err == nil && off.Request != "" && s.onNet != nil {
		apply = func() { s.onNet(off) }
	}
	return apply, err
}

func (r *Rooms) SettleNetwork(ctx context.Context) (Network, error) {
	if err := r.settleAllowances(ctx); err != nil {
		return Network{}, err
	}
	now := r.m.now()
	q := store.Request{ID: r.newID(), Kind: store.RequestNetwork, Action: NetworkOff, Created: now, DecidedAt: now}
	id, err := r.m.st.TakeBackNetwork(ctx, q, r.m.now, mayTakeBack)
	if err != nil || id == "" {
		return Network{}, err
	}
	slog.Warn("networking turned off again: the setup permission that turned it on ended unused", "permission", id)
	return Network{State: NetworkOff, Request: q.ID, At: now}, nil
}

func (r *Rooms) settleAllowances(ctx context.Context) error {
	ended, err := r.m.st.SettleAllowances(ctx, r.m.now, allowanceOver)
	for _, a := range ended {
		slog.Warn("setup permission ended", "id", a.ID, "why", a.Why)
	}
	return err
}
