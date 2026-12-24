package node

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

const (
	EffectApplied = "applied"
	EffectPending = "pending"
)

type Confirmation struct {
	ID     string
	State  string
	Reason string
	Entry  string
	Effect string

	Entries []string
}

const (
	ReasonSelf        = "a machine cannot add or make itself an admin; to stop carrying a room, leave it"
	ReasonNotWaiting  = "the change it would second is no longer waiting for a second admin"
	ReasonRoomGone    = "the room is no longer held here"
	ReasonActionMoved = "the room changed: signing now would "
	ReasonTooMany     = "too many requests are waiting in this room"
	errNotPendingText = "request is not pending"
	ReasonNeedsInvite = "a machine joins only through an invite it previewed and accepted; make an invite"
	ReasonTermsMoved  = "the machine's role or history permission changed since it was shown; make a new invite"
	ReasonQuorumMoved = "the number of admins changed since the request was made, so the entries it needs differ; make a new request"
	ReasonNoGrant     = "the machine is still a member: approving lets it fetch the room's log and signs nothing"
	ReasonNotAdmitted = "the room's admins changed since the invite was accepted, so the joiner would not be admitted now; make a new invite"
)

const ReasonNotCaughtUp = "not_caught_up"

var ErrNotCaughtUp = &UserError{Code: ErrorNotCaughtUp, Msg: ReasonNotCaughtUp + ": this machine has not caught up with the room's log from " +
	"another member since it started; signing now risks a fork if it was restored from an older copy"}

type ConfirmOpts struct {
	NotCaughtUpOK bool

	Shown string
}

const RequestChangedText = "the request changed since the page showed it; reload and decide again"

func (r *Rooms) Confirm(ctx context.Context, id string, approve bool, o ConfirmOpts) (Confirmation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	q, err := r.m.st.GetRequest(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return Confirmation{}, codedErr(ErrorNotFound, "no such request")
	}
	if err != nil {
		return Confirmation{}, err
	}
	if q.Kind == store.RequestSendFiles { // Surface.Confirm decides these, with the terms shown
		return Confirmation{}, errSendNeedsTerms
	}
	if o.Shown != "" && q.State != store.RequestPending {

		return Confirmation{}, &UserError{errNotPendingText, ErrorAlreadyDone}
	}
	if q.State == store.RequestFailed {

		return Confirmation{ID: id, State: q.State, Reason: q.Reason}, nil
	}
	if q.State != store.RequestPending {
		return Confirmation{}, &UserError{errNotPendingText, ErrorAlreadyDone}
	}
	if o.Shown != "" {
		label := ""
		if q.Room != "" {
			lr, err := r.m.st.LogRoom(ctx, q.Room)
			if err != nil {
				return Confirmation{}, err
			}
			label = r.ShownLabel(q.Room, lr.Label)
		}
		if requestText(q, label, r.memberNamesLocked(q.Room)) != o.Shown {
			return Confirmation{}, &UserError{Msg: RequestChangedText}
		}
	}
	now := r.m.now()

	raiseNext := func() {
		if rl := r.rooms[q.Room]; rl != nil {
			_ = r.raiseWaiting(ctx, rl)
		}
	}
	if !approve {
		if err := r.m.st.DecideRequest(ctx, id, store.RequestDeclined, "", now); err != nil {
			return Confirmation{}, err
		}
		raiseNext()
		return Confirmation{ID: id, State: store.RequestDeclined}, nil
	}
	fail := func(reason string) (Confirmation, error) {
		if err := r.m.st.DecideRequest(ctx, id, store.RequestFailed, reason, now); err != nil {
			return Confirmation{}, err
		}
		raiseNext()
		return Confirmation{ID: id, State: store.RequestFailed, Reason: reason}, nil
	}
	invited, expired, err := r.inviteOf(ctx, q, now)
	if err != nil || expired {
		if err != nil {
			return Confirmation{}, err
		}
		return Confirmation{ID: id, State: store.RequestFailed, Reason: store.ReasonInviteExpired}, nil
	}
	rl := r.rooms[q.Room]
	if rl == nil {
		return fail(ReasonRoomGone)
	}
	if reason := r.check(rl, q); reason != "" {
		return fail(reason)
	}

	override := false
	if q.Action != ActionRejoin && !r.maySign(rl) {
		if !o.NotCaughtUpOK {
			return Confirmation{}, ErrNotCaughtUp
		}
		override = true
	}
	if q.Action == ActionRejoin {

		_, err := r.m.st.ApplyLog(ctx, store.LogBatch{Room: rl.id, Gen: rl.gen, Complete: id, Now: r.m.now(), Clock: r.m.now})
		if errors.Is(err, store.ErrInviteExpired) {
			if _, err := r.m.st.ExpireInvites(ctx, r.m.now()); err != nil {
				return Confirmation{}, err
			}
			return Confirmation{ID: id, State: store.RequestFailed, Reason: store.ReasonInviteExpired}, nil
		}
		if err != nil {
			return Confirmation{}, err
		}
		return Confirmation{ID: id, State: store.RequestApproved, Effect: EffectApplied, Reason: ReasonNoGrant}, nil
	}
	c, reason, err := r.signApproved(ctx, rl, q, invited, completion{notCaughtUp: override})
	switch {
	case errors.Is(err, store.ErrInviteExpired):

		if _, err := r.m.st.ExpireInvites(ctx, r.m.now()); err != nil {
			return Confirmation{}, err
		}
		return Confirmation{ID: id, State: store.RequestFailed, Reason: store.ReasonInviteExpired}, nil
	case err != nil:
		return Confirmation{}, err
	case reason != "":
		return fail(reason)
	}
	return c, nil
}

func (r *Rooms) signApproved(ctx context.Context, rl *roomLog, q store.Request, invited bool, done completion) (c Confirmation, reason string, err error) {

	steps := []store.Request{q}
	if q.Kind == string(core.EntryAdd) && q.Action == ActionAdmitAdmin {
		add, promote := q, q
		add.Action = ActionAdmit
		promote.Kind, promote.Action, promote.History = string(core.EntryAdmin), ActionPromote, false
		steps = []store.Request{add, promote}
	}
	var signed []*core.VerifiedEntry
	for _, step := range steps {
		v, err := r.sign(ctx, rl, step, signed...)
		if err != nil {
			return Confirmation{}, "", err
		}
		signed = append(signed, v)
	}

	var acc []*core.VerifiedEntry
	for _, eid := range sortedIDs(rl.ents) {
		if rl.state[eid].State == store.LogAccepted {
			acc = append(acc, rl.ents[eid])
		}
	}
	dry, err := members.ResolveRoom(rl.createID, append(acc, signed...))
	if err != nil {
		return Confirmation{}, "", err
	}
	var wires [][]byte
	var ids []string
	for _, v := range signed {
		if eff := dry.Effects[v.ID()]; !eff.Applied && eff.Reason != members.ReasonNeedsSecond {
			return Confirmation{}, eff.Reason, nil
		}
		wires, ids = append(wires, v.Wire()), append(ids, v.ID())
	}
	if invited && !slices.Contains(dry.Members, q.Node) {

		return Confirmation{}, ReasonNotAdmitted, nil
	}
	done.request, done.entry = q.ID, strings.Join(ids, ",")
	res, err := r.ingest(ctx, rl, 0, wires, &done)
	if err != nil {
		return Confirmation{}, "", err
	}
	for _, x := range res {
		if x.Disposition != members.Accepted {
			return Confirmation{}, "", errors.New("own entry not accepted: " + x.Reason)
		}
	}
	last := ids[len(ids)-1]
	c = Confirmation{ID: q.ID, State: store.RequestApproved, Entry: last, Effect: EffectApplied, Entries: ids}
	if eff := rl.st.Effects[last]; !eff.Applied {
		c.Effect, c.Reason = EffectPending, eff.Reason
	}
	return c, "", nil
}

func (r *Rooms) maySign(rl *roomLog) bool {
	if len(rl.st.Members) <= 1 {
		return true
	}
	return rl.pulled
}

func (r *Rooms) check(rl *roomLog, q store.Request) string {
	st := rl.st
	self := r.m.ID
	member, admin := slices.Contains(st.Members, q.Node), slices.Contains(st.Admins, q.Node)
	switch {
	case !slices.Contains(st.Admins, self):
		return members.ReasonNotAdmin
	case q.Action == ActionRejoin && !member:
		return members.ReasonNotMember
	case q.Action == ActionRejoin && effectiveTerms(st, "", false, q.Node) != store.Terms{Member: true, Role: q.Role, History: q.History}:
		return ReasonTermsMoved
	case q.Action == ActionRejoin:
		return ""
	case q.Admins != 0 && q.Seconds == "" && len(st.Admins) != q.Admins:
		return ReasonQuorumMoved
	case q.Node == self && q.Kind == string(core.EntryRemove):
		return members.ReasonSelfVote + "; to stop carrying a room, leave it"
	case q.Node == self:
		return ReasonSelf
	case q.Kind == string(core.EntryAdd) && member:
		return members.ReasonAlreadyMember
	case q.Kind == string(core.EntryRemove) && !member:
		return members.ReasonNotMember
	case q.Kind == string(core.EntryAdmin) && admin:
		return members.ReasonAlreadyAdmin
	}
	if now := requestAction(st, q); now != q.Action {
		return ReasonActionMoved + now + " instead of " + q.Action
	}
	if q.Seconds != "" {
		if eff, ok := st.Effects[q.Seconds]; !ok || eff.Applied || eff.Reason != members.ReasonNeedsSecond {
			return ReasonNotWaiting
		}
	}
	return ""
}
