package node

// What an agent does under a setup permission (D98), with no person
// there. Each act names the permission to the store, which runs the rule
// (allow_rules.go) in the transaction that does it. A caller reaches these
// only through the local API's allow calls; the person's own calls (net,
// room/invite, room/join, confirm) mean what they always did.

import (
	"context"
	"encoding/hex"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// ErrNoPermission is all a refused agent is told: not the command that
// would give it the permission (D98).
var ErrNoPermission = &UserError{Msg: "a person must allow this on this computer", Code: ErrorNoPermission}

// openAllowance is the newest open permission that the first of matches
// takes, or else the next: one that covers the act exactly, then one that
// will refuse it and has that in its record.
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

// agentLabel is the label an agent gave for itself. It proves nothing.
func agentLabel(by string) string {
	if l := core.CleanLabel(by); core.ValidLabel(l) {
		return l
	}
	return "agent"
}

// refused notes err in the record of permission id when the rules refused,
// and returns it as the answer to the caller.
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

// AllowedNet turns networking on under a permission, only as the person
// was shown and only from off. want is what the caller asked for: its
// State may be "" and its Listen too, for what the permission says. With
// networking on already it changes nothing, and returns that if it is what
// was asked for.
func (s *Surface) AllowedNet(ctx context.Context, by string, want Network) (Network, error) {
	state := func(a store.Allowance) bool { return a.Net == "" || want.State == "" || a.Net == want.State }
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

// AllowedInvite makes an invite to room under its permission: for an
// ordinary member, without history, short code or link URL, for
// AllowInviteTTL, whatever the agent wanted.
func (s *Surface) AllowedInvite(ctx context.Context, by, room string) (Invitation, error) {
	id, err := s.ResolveRoom(ctx, room)
	if err != nil {
		return Invitation{}, err
	}
	a, err := s.openAllowance(ctx, func(a store.Allowance) bool { return a.Kind == store.AllowRoom && a.Room == id })
	if err != nil {
		return Invitation{}, err
	}
	_, addrs, err := s.inviteTarget(ctx, id)
	if err != nil {
		return Invitation{}, err
	}
	addrs = slices.DeleteFunc(addrs, core.ValidLinkURL)
	r := s.r
	r.mu.Lock()
	defer r.mu.Unlock()
	inv, token, err := r.draftInvite(id, RoleMember, false, addrs)
	if err != nil {
		return Invitation{}, err
	}
	if inv.Expires = inv.Created.Add(AllowInviteTTL); inv.Expires.After(a.Expires) {
		inv.Expires = a.Expires
	}
	sole := r.soleAdmin(r.rooms[id])
	u := r.under(a, by, func(f store.AllowanceFacts) error { return mayInvite(f, sole) })
	if err := r.m.st.CreateAllowedInvite(ctx, inv, u); err != nil {
		return Invitation{}, r.refused(ctx, a.ID, err, false)
	}
	slog.Warn("invite made "+allowedBy(a.Created, u.By), "permission", a.ID, "room", id)
	return Invitation{Token: token, Expires: inv.Expires, Room: id, Role: inv.Role}, nil
}

// openRefused is the code that answers the opening of an invite which the
// rules of permission id refused with err, and notes it in the record. A
// machine the permission does not name learns no more than one with a
// wrong secret.
func (r *Rooms) openRefused(ctx context.Context, id string, err error) string {
	_ = r.refused(ctx, id, err, false) // the answer is the code
	if serr := r.settleAllowances(ctx); serr != nil {
		slog.Warn("setup permissions", "err", serr)
	}
	if a, err := r.m.st.GetAllowance(ctx, id); err == nil && !a.Open() {
		return CodeRevoked
	}
	return CodeBadSecret
}

// approveAllowed approves, with no person there, the join request id that
// inv raised, if the permission inv was made under covers it. Whatever
// stands against it leaves the request waiting for the person, and the
// place free. again: it was refused before. The caller holds r.mu.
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
	// Asked first, so that nothing is signed for a join that is refused;
	// asked again in the transaction that stores what was signed.
	if err := r.m.st.CheckApproval(ctx, q.ID, u); err != nil {
		return r.refused(ctx, a.ID, err, again)
	}
	if why := r.check(rl, q); why != "" {
		return r.refused(ctx, a.ID, uncovered(why), again)
	}
	if err := hookAt("allow:sign"); err != nil { // tests: the permission ends, or the daemon, before the approval is stored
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

// DecideAllowed decides again the joins that wait although their invites
// were made under a permission: after a restart between the accept and
// the approval, and once this machine has caught up with the room's log.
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

// joinEnded is the outcome of rec, a join from admin that a permission
// covered and that has ended: an agent that asks again is told how, also
// when the permission ended with it. A signed one is an ordinary member's
// (joinedAs).
func joinEnded(rec store.Join, admin string) (JoinOutcome, bool) {
	if rec.Allowance == "" || rec.Admin != admin || rec.State == store.JoinAccepted {
		return JoinOutcome{}, false
	}
	o := JoinOutcome{State: map[string]string{store.JoinSigned: JoinStateSigned, store.JoinExpired: JoinStateExpired,
		store.JoinRemoved: JoinStateRemoved, store.JoinRefused: JoinStateRefused, store.JoinLeft: JoinStateRefused}[rec.State], Room: rec.Room, Reason: rec.Reason}
	if o.State == JoinStateSigned {
		o.Role = RoleMember
	}
	return o, true
}

// AllowedJoin joins the room of the invite in token under the permission
// to accept one from its admin machine, and waits up to wait. Nothing is
// dialled before the machine the invite names is the one the person named.
// Asked again with the same invite, it follows the join it began.
func (s *Surface) AllowedJoin(ctx context.Context, by, token string, wait time.Duration) (JoinOutcome, error) {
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
	if o, ok := joinEnded(rec, admin); ok {
		return o, nil
	}
	began := rec.Allowance != "" && rec.State == store.JoinAccepted
	var u store.Under
	if began { // it has its answer already; nothing is accepted anew
		if rec.Admin != admin { // the same secret, another machine: not the invite accepted
			return JoinOutcome{}, s.r.refused(ctx, rec.Allowance, uncovered(whyAdmin+admin), false)
		}
		u = s.r.under(store.Allowance{ID: rec.Allowance}, by, nil)
	} else {
		join := func(a store.Allowance) bool { return a.Kind == store.AllowJoin }
		a, err := s.openAllowance(ctx, func(a store.Allowance) bool { return join(a) && slices.Contains(a.Machines, admin) }, join)
		if err != nil {
			return JoinOutcome{}, err
		}
		u = s.r.under(a, by, func(f store.AllowanceFacts) error { return mayDial(f, admin, len(tok.Links)) })
		if err := s.m.st.CheckAllowance(ctx, u); err != nil {
			return JoinOutcome{}, s.r.refused(ctx, a.ID, err, false)
		}
	}
	if err := s.dials(); err != nil {
		return JoinOutcome{}, err
	}
	p, err := s.j.JoinPreview(ctx, token, false)
	if errors.Is(err, ErrInviteUsed) { // the daemon's own polling finished it just now
		if rec, rerr := s.m.st.GetJoin(ctx, secretHash(tok.Secret)); rerr == nil {
			if o, ok := joinEnded(rec, admin); ok {
				return o, nil
			}
		}
	}
	if err != nil {
		return JoinOutcome{}, err
	}
	u.Check = func(f store.AllowanceFacts) error { return mayJoin(f, p, len(tok.Links)) }
	if began && p.State == JoinStatePreviewed { // its accept never arrived: sent again only while it is allowed
		u.Check = func(f store.AllowanceFacts) error { return mayUse(f, store.AllowJoin) }
	}
	if !began || p.State == JoinStatePreviewed { // before the accept, so that an admin's invite is never accepted
		if err := s.m.st.CheckAllowance(ctx, u); err != nil {
			return JoinOutcome{}, s.r.refused(ctx, u.ID, err, false)
		}
	}
	o, err := s.j.joinAccept(ctx, token, p.ID, min(wait, MaxWait), false, &u)
	if serr := s.SeedBook(ctx); err == nil {
		err = serr
	}
	if err != nil {
		return o, s.r.refused(ctx, u.ID, err, false)
	}
	slog.Warn("joining under a setup permission", "permission", u.ID, "room", o.Room, "admin", admin, "state", o.State)
	return o, nil
}
