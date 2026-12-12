package node

// Setup permissions (D98): given, shown, stopped and dismissed by a
// person. What they cover is in allow_rules.go, and what an agent does
// under one in allow_use.go. Nothing here is sent to another machine.

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// AllowAsk is the permission a person asks for.
type AllowAsk struct {
	Join     bool          // on the computer that joins; otherwise for Room
	Room     string        // a label or an id
	Machines []string      // full node ids: who may join, or the one admin machine
	Places   int           // how many may join; 0: as many as Machines, or 1
	Lasts    time.Duration // 0: AllowDefault
	Listen   string        // the address to listen on, if networking is off
}

// AllowOffer is a permission as it would be given, for the person to agree
// to: Text says it in words, with the date and time it ends.
type AllowOffer struct {
	Allowance store.Allowance
	Text      string
}

// nodeID reads a node id as a person may write it: Fingerprint's groups.
func nodeID(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), "")) }

// soleAdmin reports whether this machine is the only admin of rl.
func (r *Rooms) soleAdmin(rl *roomLog) bool { return slices.Equal(rl.st.Admins, []string{r.m.ID}) }

// known reports whether any entry of rl's log names node, whatever became
// of that entry: it is, was or was to be a member.
func (r *Rooms) known(rl *roomLog, node string) bool {
	for _, v := range rl.ents {
		if v.Fields().Target == node {
			return true
		}
	}
	return slices.Contains(rl.st.Members, node)
}

// OfferAllow says what the permission ask would allow. Nothing is stored.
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
		// Suitable as it is: the permission changes nothing of it.
	case net.State != NetworkOff:
		return AllowOffer{}, codedErr(ErrorNetworkingOff, "this computer only connects out, so no computer could reach it to join, and a "+
			"permission never replaces a networking decision; run a2p2 net on first")
	case ask.Join:
		a.Net = NetworkOutbound
	default:
		if err := checkListen(ask.Listen); err != nil {
			return AllowOffer{}, err
		}
		a.Net, a.Listen = NetworkOn, ask.Listen
	}
	return AllowOffer{Allowance: a, Text: offerText(a, label, net)}, nil
}

// allowRoom is the room a permission may be for: held here, not the local
// room, this machine its only admin, and none of machines ever in it.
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

// GiveAllow gives the permission ask until expires, if the person was
// shown exactly what it allows now (shown, an offer's text). Like Confirm
// it trusts the caller that a person agreed: the CLI calls it only at a
// terminal, outside an agent's shell, and no agent tool reaches it.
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
	apply, err := s.settle(ctx) // one it replaced may have ended unused
	if err != nil {
		return AllowanceView{}, err
	}
	defer apply()
	a, err := s.m.st.GetAllowance(ctx, o.Allowance.ID)
	if err != nil {
		return AllowanceView{}, err
	}
	slog.Warn("setup permission given (a2p2 allow setup)", "id", a.ID, "kind", a.Kind, "room", a.Room,
		"machines", a.Machines, "places", a.Places, "until", alertTime(a.Expires))
	return s.allowanceView(ctx, a)
}

// Allowances lists every permission given, the newest first. It ends those
// that are over, and leaves networking to SettleAllowances: reading a
// record must not restart it.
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

// shownAllowances are the permissions with something left for a person to
// see: open ones, and ended ones not dismissed.
func (s *Surface) shownAllowances(ctx context.Context) ([]AllowanceView, error) {
	vs, err := s.Allowances(ctx)
	return slices.DeleteFunc(vs, func(v AllowanceView) bool { return !v.Open() && !v.Shown() }), err
}

// StopAllow ends the permission id, or every open one when id is empty,
// and returns those that ended. What was set up under them stays.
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

// DismissAllow records that a person saw the record of permission id at
// rev; what happens after that shows it again.
func (s *Surface) DismissAllow(ctx context.Context, id string, rev int64) error {
	err := s.m.st.DismissAllowance(ctx, id, rev)
	if errors.Is(err, store.ErrNotFound) {
		return codedErr(ErrorNotFound, "no such permission")
	}
	return err
}

// SettleAllowances ends the permissions whose time is over, or whose clock
// was set back, and turns networking off again where one that ended unused
// had turned it on. The daemon calls it at start and every minute; what
// is over refuses every act at once, whether or not this ran.
func (s *Surface) SettleAllowances(ctx context.Context) error {
	apply, err := s.settle(ctx)
	if err == nil {
		apply()
	}
	return err
}

// settle is SettleAllowances with the networking it decided applied by
// apply, which the caller calls last: the daemon then starts a new run,
// which ends the calls of this one.
func (s *Surface) settle(ctx context.Context) (apply func(), err error) {
	apply = func() {}
	off, err := s.r.SettleNetwork(ctx)
	if err == nil && off.Request != "" && s.onNet != nil {
		apply = func() { s.onNet(off) }
	}
	return apply, err
}

// SettleNetwork ends the permissions whose time is over and, when one that
// turned networking on ended unused, records that networking is off, which
// it returns (Request empty: nothing changed). The daemon calls it before
// it applies the networking decided last, so that a start long after the
// end opens nothing.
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
