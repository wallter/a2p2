package node

import (
	"context"
	"encoding/hex"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

var ErrNoPermission = &UserError{Msg: "a person must allow this on this computer", Code: ErrorNoPermission}

func (s *Surface) openAllowance(ctx context.Context, matches ...func(store.Allowance) bool) (store.Allowance, error) {
	if err := s.r.settleAllowances(ctx); err != nil {
		return store.Allowance{}, err
	}
	as, err := s.m.st.Allowances(ctx)
	if err != nil {
		return store.Allowance{}, err
	}
	for _, match := range matches {
		for _, a := range as {
			if a.Open() && match(a) {
				return a, nil
			}
		}
	}
	return store.Allowance{}, ErrNoPermission
}

func (r *Rooms) under(a store.Allowance, by string, check func(store.AllowanceFacts) error) store.Under {
	return store.Under{ID: a.ID, By: agentLabel(by), Clock: r.m.now, Check: check}
}

func agentLabel(by string) string {
	if l := core.CleanLabel(by); core.ValidLabel(l) {
		return l
	}
	return "agent"
}

func (r *Rooms) refused(ctx context.Context, id string, err error, again bool) error {
	var no *AllowRefused
	if !errors.As(err, &no) {
		return err
	}
	if nerr := r.m.st.RefuseAllowance(ctx, id, no.Why, again); nerr != nil {
		return nerr
	}
	if !again {
		slog.Warn("refused under a setup permission", "id", id, "why", no.Why)
	}
	return codedErr(ErrorNotAllowed, "%s", no.Error())
}

func (s *Surface) AllowedNet(ctx context.Context, by string, want Network) (Network, error) {
	state := func(a store.Allowance) bool {
		return a.Kind != store.AllowPair && (a.Net == "" || want.State == "" || a.Net == want.State)
	}
	a, err := s.openAllowance(ctx, func(a store.Allowance) bool {
		return state(a) && (want.Listen == "" || a.Listen == want.Listen)
	}, state)
	if err != nil {
		return Network{}, err
	}
	now, err := LoadNetwork(ctx, s.m.st)
	switch {
	case err != nil:
		return Network{}, err
	case now.State != NetworkOff && !netServes(now, want):
		return Network{}, s.r.refused(ctx, a.ID, uncovered(whyNetTerms), false)
	case now.State != NetworkOff:
		return now, nil
	}
	n := Network{State: a.Net, Listen: a.Listen}
	if want.Listen != "" {
		n.Listen = want.Listen
	}
	q := store.Request{ID: s.r.newID(), Kind: store.RequestNetwork, Action: n.State, Name: n.Listen,
		Created: s.m.now(), DecidedAt: s.m.now()}
	if n.State == NetworkOn {
		q.Role = roleIPv6
	}
	if err := s.m.st.RecordAllowedDecision(ctx, q, s.r.under(a, by, mayNetwork)); err != nil {
		return Network{}, s.r.refused(ctx, a.ID, err, false)
	}
	n = networkOf(q)
	slog.Warn("networking turned on "+allowedBy(a.Created, agentLabel(by)), "permission", a.ID, "state", n.State, "listen", n.Listen)
	if s.onNet != nil {
		s.onNet(n)
	}
	return n, nil
}

func (s *Surface) AllowedInvite(ctx context.Context, by, room string) (Invitation, error) {
	id, err := s.ResolveRoom(ctx, room)
	if err != nil {
		return Invitation{}, err
	}
	a, err := s.openAllowance(ctx, func(a store.Allowance) bool { return a.Kind == store.AllowRoom && a.Room == id })
	if err != nil {
		return Invitation{}, err
	}
	return s.inviteUnder(ctx, by, id, a)
}

func (s *Surface) inviteUnder(ctx context.Context, by, id string, a store.Allowance) (Invitation, error) {
	_, addrs, err := s.inviteTarget(ctx, id)
	if err != nil {
		return Invitation{}, err
	}
	r := s.r
	r.mu.Lock()
	defer r.mu.Unlock()
	inv, token, err := r.draftInvite(id, RoleMember, a.Kind == store.AllowPair, addrs)
	if err != nil {
		return Invitation{}, err
	}
	if inv.Expires = inv.Created.Add(AllowInviteTTL); a.Kind != store.AllowPair && inv.Expires.After(a.Expires) {
		inv.Expires = a.Expires
	}
	sole := r.soleAdmin(r.rooms[id])
	u := r.under(a, by, func(f store.AllowanceFacts) error { return mayInvite(f, sole) })
	if err := r.m.st.CreateAllowedInvite(ctx, inv, u); err != nil {
		return Invitation{}, r.refused(ctx, a.ID, err, false)
	}
	slog.Warn("invite made "+allowedBy(a.Created, u.By), "permission", a.ID, "room", id)
	return Invitation{Token: token, Expires: inv.Expires, Room: id, Role: inv.Role, History: inv.History}, nil
}

func (r *Rooms) openRefused(ctx context.Context, id string, err error) string {
	_ = r.refused(ctx, id, err, false)
	if serr := r.settleAllowances(ctx); serr != nil {
		slog.Warn("setup permissions", "err", serr)
	}
	if a, err := r.m.st.GetAllowance(ctx, id); err == nil && !a.Open() {
		return wire.CodeRevoked
	}
	return wire.CodeBadSecret
}

func (r *Rooms) approveAllowed(ctx context.Context, rl *roomLog, inv store.Invite, again bool) error {
	if err := r.settleAllowances(ctx); err != nil {
		return err
	}
	a, err := r.m.st.GetAllowance(ctx, inv.Allowance)
	if err != nil {
		return err
	}
	q, err := r.m.st.GetRequest(ctx, inv.Request)
	if err != nil || q.State != store.RequestPending {
		return err
	}
	u := r.under(a, inv.AllowedBy, func(f store.AllowanceFacts) error {
		return mayApprove(f, roomFacts{SoleAdmin: r.soleAdmin(rl), CaughtUp: r.maySign(rl), Known: r.known(rl, q.Node)})
	})

	if err := r.m.st.CheckApproval(ctx, q.ID, u); err != nil {
		return r.refused(ctx, a.ID, err, again)
	}
	if why := r.check(rl, q); why != "" {
		return r.refused(ctx, a.ID, uncovered(why), again)
	}
	if err := r.m.hookAt("allow:sign"); err != nil {
		return err
	}
	_, why, err := r.signApproved(ctx, rl, q, true, completion{under: &u})
	switch {
	case errors.Is(err, store.ErrInviteExpired):
		_, err := r.m.st.ExpireInvites(ctx, r.m.now())
		return err
	case err != nil:
		return r.refused(ctx, a.ID, err, again)
	case why != "":
		return r.refused(ctx, a.ID, uncovered(why), again)
	}
	slog.Warn("computer let in "+allowedBy(a.Created, u.By), "permission", a.ID, "room", rl.id, "machine", q.Node, "name", q.Name)
	return nil
}

func (r *Rooms) DecideAllowed(ctx context.Context) error {
	if _, err := r.m.st.ExpireInvites(ctx, r.m.now()); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	invs, err := r.m.st.PendingAllowed(ctx)
	if err != nil {
		return err
	}
	for _, inv := range invs {
		rl := r.rooms[inv.Room]
		if rl == nil {
			continue
		}
		var ue *UserError
		if err := r.approveAllowed(ctx, rl, inv, true); err != nil && !errors.As(err, &ue) {
			return err
		}
	}
	return nil
}

// endedStates are the outcomes of joins that are over.
var endedStates = map[string]string{store.JoinSigned: wire.JoinStateSigned, store.JoinExpired: wire.JoinStateExpired,
	store.JoinRemoved: wire.JoinStateRemoved, store.JoinRefused: wire.JoinStateRefused, store.JoinLeft: wire.JoinStateRefused}

func joinEnded(rec store.Join, admin string) (JoinOutcome, bool) {
	if rec.Allowance == "" || rec.Admin != admin || rec.State == store.JoinAccepted {
		return JoinOutcome{}, false
	}
	o := JoinOutcome{State: endedStates[rec.State], Room: rec.Room, Reason: rec.Reason}
	if o.State == wire.JoinStateSigned {
		o.Role, o.History = RoleMember, rec.History
	}
	return o, true
}

func (s *Surface) AllowedJoin(ctx context.Context, by, token string, wait time.Duration) (JoinOutcome, error) {
	return s.joinUnder(ctx, by, token, wait, store.Allowance{})
}

func (s *Surface) joinUnder(ctx context.Context, by, token string, wait time.Duration, pair store.Allowance) (JoinOutcome, error) {
	if s.j == nil {
		return JoinOutcome{}, userErr("joining is not available")
	}
	tok, err := core.DecodeToken(token)
	if err != nil {
		return JoinOutcome{}, userErr("not an invite: %v", err)
	}
	admin := hex.EncodeToString(tok.Fingerprint[:])
	rec, err := s.m.st.GetJoin(ctx, secretHash(tok.Secret))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return JoinOutcome{}, err
	}
	if rec.Allowance != "" && (pair.ID != "") != strings.HasPrefix(rec.Allowance, store.PairIDPrefix) {
		return JoinOutcome{}, ErrNoPermission
	}
	if o, ok := joinEnded(rec, admin); ok {
		return o, nil
	}
	began := rec.Allowance != "" && rec.State == store.JoinAccepted
	var u store.Under
	if began {
		if pair.ID != "" && rec.Allowance != pair.ID {
			return JoinOutcome{}, ErrNoPermission
		}
		if rec.Admin != admin {
			return JoinOutcome{}, s.r.refused(ctx, rec.Allowance, uncovered(whyAdmin+admin), false)
		}
		u = s.r.under(store.Allowance{ID: rec.Allowance}, by, nil)
	} else {
		a := pair
		if a.ID == "" {
			join := func(a store.Allowance) bool { return a.Kind == store.AllowJoin }
			a, err = s.openAllowance(ctx, func(a store.Allowance) bool { return join(a) && slices.Contains(a.Machines, admin) }, join)
			if err != nil {
				return JoinOutcome{}, err
			}
		}
		u = s.r.under(a, by, func(f store.AllowanceFacts) error { return mayDial(f, admin) })
		if err := s.m.st.CheckAllowance(ctx, u); err != nil {
			return JoinOutcome{}, s.r.refused(ctx, a.ID, err, false)
		}
	}
	if err := s.dials(); err != nil {
		return JoinOutcome{}, err
	}
	p, err := s.j.JoinPreview(ctx, token)
	if errors.Is(err, ErrInviteUsed) {
		if rec, rerr := s.m.st.GetJoin(ctx, secretHash(tok.Secret)); rerr == nil {
			if o, ok := joinEnded(rec, admin); ok {
				return o, nil
			}
		}
	}
	if err != nil {
		return JoinOutcome{}, err
	}
	u.Check = func(f store.AllowanceFacts) error { return mayJoin(f, p) }
	if began && p.State == wire.JoinStatePreviewed {
		u.Check = func(f store.AllowanceFacts) error { return mayUse(f, store.AllowJoin) }
	}
	if !began || p.State == wire.JoinStatePreviewed {
		if err := s.m.st.CheckAllowance(ctx, u); err != nil {
			return JoinOutcome{}, s.r.refused(ctx, u.ID, err, false)
		}
	}
	o, err := s.j.joinAccept(ctx, token, p.ID, min(wait, MaxWait), &u, s.book)
	if err != nil {
		return o, s.r.refused(ctx, u.ID, err, false)
	}
	slog.Warn("joining under a setup permission", "permission", u.ID, "room", o.Room, "admin", admin, "state", o.State)
	return o, nil
}
