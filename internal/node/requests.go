package node

import (
	"context"
	"encoding/hex"
	"errors"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

type Change struct {
	Kind   core.EntryKind
	Target string
	Name   string

	History bool

	Admin bool
}

const (
	ActionAdmit      = "admit"
	ActionAdmitAdmin = "admit_admin"
	ActionPromote    = "promote"
	ActionRemove     = "remove"

	ActionRejoin = "rejoin"
)

const fromWithHistory = true

const maxHeadsPerAuthor = 16

func actionOf(st members.State, kind, target string) string {
	switch {
	case kind == string(core.EntryRemove):
		return ActionRemove
	case kind == string(core.EntryAdd):
		return ActionAdmit
	case slices.Contains(st.Members, target):
		return ActionPromote
	}
	return ActionAdmitAdmin
}

func requestAction(st members.State, q store.Request) string {
	now := actionOf(st, q.Kind, q.Node)
	switch {
	case q.Action == ActionRejoin && slices.Contains(st.Members, q.Node):
		return ActionRejoin
	case q.Kind == string(core.EntryAdd) && q.Action == ActionAdmitAdmin && now == ActionAdmit:
		return ActionAdmitAdmin
	}
	return now
}

func roleOf(action string) string {
	switch action {
	case ActionAdmit:
		return "member"
	case ActionAdmitAdmin, ActionPromote:
		return "admin"
	}
	return ""
}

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

func (r *Rooms) Propose(ctx context.Context, room string, c Change) (store.Request, error) {
	return r.propose(ctx, room, c, false)
}

func (r *Rooms) propose(ctx context.Context, room string, c Change, admit bool) (store.Request, error) {
	c, err := checkChange(c)
	if err != nil {
		return store.Request{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	rl, err := r.room(room)
	if err != nil {
		return store.Request{}, err
	}
	if !admit && c.Kind != core.EntryRemove && !slices.Contains(rl.st.Members, c.Target) {
		return store.Request{}, &UserError{ReasonNeedsInvite, ErrorNotAllowed}
	}
	q, err := r.prepare(ctx, rl, c)
	if err != nil {
		return store.Request{}, err
	}
	switch err := r.m.st.CreateRequest(ctx, q); {
	case errors.Is(err, store.ErrTooManyPending):
		return store.Request{}, &UserError{ReasonTooMany, ErrorNotAllowed}
	case err != nil:
		return store.Request{}, err
	}
	q.Cap = 0
	return q, nil
}

func checkChange(c Change) (Change, error) {
	switch c.Kind {
	case core.EntryAdd, core.EntryRemove, core.EntryAdmin:
	default:
		return c, userErr("a change adds, removes or makes an admin")
	}
	if !core.ValidNode(c.Target) {
		return c, userErr("bad node id")
	}
	if c.Kind == core.EntryAdd && c.Name == "" || c.Name != "" && !core.ValidLabel(c.Name) {
		return c, userErr("bad or missing name for the machine")
	}
	if c.Kind == core.EntryRemove {
		c.Name, c.History = "", false
	}
	if c.Kind != core.EntryAdd {
		c.Admin = false
	}
	return c, nil
}

func (r *Rooms) prepare(ctx context.Context, rl *roomLog, c Change) (store.Request, error) {
	q := store.Request{Kind: string(c.Kind), Room: rl.id, Node: c.Target, Name: c.Name,
		Action: actionOf(rl.st, string(c.Kind), c.Target), Created: r.m.now(), State: store.RequestPending}
	if c.Admin && q.Action == ActionAdmit {
		q.Action = ActionAdmitAdmin
	}
	return r.prepared(ctx, rl, q, c.History)
}

func (r *Rooms) prepared(ctx context.Context, rl *roomLog, q store.Request, history bool) (store.Request, error) {
	if q.Action == ActionAdmit || q.Action == ActionAdmitAdmin {
		q.History = history
	}
	if q.Action != ActionRejoin {
		q.Role = roleOf(q.Action)
	}
	if q.Action == ActionAdmitAdmin || q.Action == ActionPromote {
		q.Admins = len(rl.st.Admins)
	}
	if reason := r.check(rl, q); reason != "" {
		if reason == members.ReasonNotAdmin {
			return store.Request{}, codedErr(ErrorNotAllowed, "only an admin of this room can change its membership")
		}
		return store.Request{}, &UserError{Msg: reason}
	}
	pending, err := r.m.st.Requests(ctx, rl.id, store.RequestPending)
	if err != nil {
		return store.Request{}, err
	}

	own, removing := 0, false
	for _, p := range pending {
		if p.Seconds == "" {
			own++
			removing = removing || p.Kind == string(core.EntryRemove) && p.Node == q.Node
		}
	}
	q.Cap = MaxPendingRequests
	if q.Kind == string(core.EntryRemove) && slices.Contains(rl.st.Admins, q.Node) && !removing {
		q.Cap = 0
	}
	if q.Cap > 0 && own >= q.Cap {
		return store.Request{}, &UserError{ReasonTooMany, ErrorNotAllowed}
	}
	q.ID = r.newID()
	return q, nil
}

func (r *Rooms) Requests(ctx context.Context) ([]store.Request, error) {
	if _, err := r.m.st.ExpireInvites(ctx, r.m.now()); err != nil {
		return nil, err
	}
	return r.m.st.Requests(ctx, "", store.RequestPending)
}

const ReasonNotCaughtUp = "not_caught_up"

var ErrNotCaughtUp = &UserError{Code: ErrorNotCaughtUp, Msg: ReasonNotCaughtUp + ": this machine has not caught up with the room's log from " +
	"another member since it started; signing now risks a fork if it was restored from an older copy"}

type ConfirmOpts struct {
	NotCaughtUpOK bool

	Shown string
}

const RequestChangedText = "the request changed since the page showed it; reload and decide again"

func (r *Rooms) Confirm(ctx context.Context, id string, approve bool, o ConfirmOpts) (Confirmation, error) {
	if r.files != nil {

		if q, err := r.m.st.GetRequest(ctx, id); err == nil && q.Kind == store.RequestSendFiles {
			if approve && q.State == store.RequestPending {
				return Confirmation{}, errSendNeedsTerms
			}
			return r.files.confirmSend(ctx, q, sendApproval{yes: approve})
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	q, err := r.m.st.GetRequest(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return Confirmation{}, codedErr(ErrorNotFound, "no such request")
	}
	if err != nil {
		return Confirmation{}, err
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
	if o.Shown != "" && q.Kind != store.RequestSendFiles {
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

func (r *Rooms) sign(ctx context.Context, rl *roomLog, q store.Request, before ...*core.VerifiedEntry) (*core.VerifiedEntry, error) {
	f := core.EntryFields{Room: rl.id, Kind: core.EntryKind(q.Kind), Target: q.Node, Name: q.Name,
		Seq: 1, Created: r.m.now()}
	if f.Kind == core.EntryAdd || f.Kind == core.EntryAdmin {

		if f.TargetKey = r.keyFor(ctx, rl, q, before); f.TargetKey == nil {
			return nil, userErr("cannot sign the change: the key of %s is not known here; it is kept when that machine opens its invite", short(q.Node))
		}
	}
	parentOf := map[string]bool{}
	var accepted []string
	look := map[string]*core.VerifiedEntry{}
	for _, v := range before {
		look[v.ID()] = v
	}
	for id, v := range rl.ents {
		if rl.state[id].State == store.LogAccepted {
			look[id] = v
		}
	}
	for _, id := range sortedIDs(look) {
		accepted = append(accepted, id)
		ef := look[id].Fields()
		for _, p := range ef.Parents {
			parentOf[p] = true
		}
		if look[id].Author() == r.m.ID && ef.Seq >= f.Seq {
			f.Seq, f.Prev = ef.Seq+1, id
		}
	}
	for _, id := range accepted {
		if !parentOf[id] || id == f.Prev {
			f.Parents = append(f.Parents, id)
		}
	}
	f.Parents = slices.Compact(f.Parents)
	if q.Action == ActionAdmit || q.Action == ActionAdmitAdmin {
		f.History = q.History
		if !q.History || fromWithHistory {
			from, err := r.heads(ctx, rl.id)
			if err != nil {
				return nil, err
			}
			f.From = from
		}
	}
	r.signs++
	e, err := core.NewEntry(r.m.key, f)
	if err != nil {
		return nil, userErr("cannot sign the change: %v", err)
	}
	return e.Verified(r.m.ownKeys())
}

func (r *Rooms) heads(ctx context.Context, room string) (map[string][]string, error) {
	out := map[string][]string{}
	err := r.m.view(ctx, room, func(v *roomView) error {
		authors := map[string]bool{}
		for _, s := range v.streams {
			authors[s.Author] = true
		}
		for _, a := range sortedIDs(authors) {
			ls, err := v.ownHeads(a)
			if err != nil {
				return err
			}
			if len(ls) > maxHeadsPerAuthor {
				return userErr("cannot sign the grant: machine %s has %d heads in this room, more than a grant may carry (%d)",
					short(a), len(ls), maxHeadsPerAuthor)
			}
			for _, l := range ls {
				out[a] = append(out[a], l.ID)
			}
		}
		return nil
	})
	if len(out) == 0 {
		out = nil
	}
	return out, err
}

type raising struct {
	reqs  []store.Request
	stale []string
}

func (r *Rooms) raise(ctx context.Context, rl *roomLog, st members.State, look func(string) *core.VerifiedEntry,
	fresh map[string]int, keep string) (raising, error) {
	var out raising
	if !slices.Contains(st.Admins, r.m.ID) {
		return out, nil
	}
	waiting := func(id string) *core.VerifiedEntry {
		if eff, ok := st.Effects[id]; !ok || eff.Applied || eff.Reason != members.ReasonNeedsSecond {
			return nil
		}
		return look(id)
	}
	removesAdmin := func(f core.EntryFields) bool {
		return f.Kind == core.EntryRemove && slices.Contains(st.Admins, f.Target)
	}
	var cands []string
	for id := range st.Effects {
		v := waiting(id)
		if v == nil || v.Author() == r.m.ID {
			continue
		}
		if f := v.Fields(); f.Kind != core.EntryAdmin && f.Kind != core.EntryRemove || f.Target == r.m.ID {
			continue
		}
		cands = append(cands, id)
	}
	if err := r.m.hookAt("ingest:requests"); err != nil {
		return out, err
	}

	pending, err := r.m.st.SecondingRequests(ctx, rl.id, true)
	if err != nil {
		return out, err
	}
	asked := map[string]bool{}
	bySigner := map[string]int{}
	removing := map[[2]string]bool{}
	total := 0
	for _, q := range pending {
		asked[q.Seconds] = true
		v := waiting(q.Seconds)
		if v == nil {
			if q.ID != keep {
				out.stale = append(out.stale, q.ID)
			}
			continue
		}

		if f := v.Fields(); removesAdmin(f) && !removing[[2]string{v.Author(), f.Target}] {
			removing[[2]string{v.Author(), f.Target}] = true
			continue
		}
		bySigner[v.Author()]++
		total++
	}

	free := func(signer string) bool {
		if total >= MaxRaisedRequests {
			return false
		}
		if bySigner[signer] < MaxRaisedPerSigner {
			return true
		}
		reserved := 0
		for _, a := range st.Admins {
			if a != signer && a != r.m.ID && bySigner[a] < MaxRaisedPerSigner {
				reserved += MaxRaisedPerSigner - bySigner[a]
			}
		}
		return total+reserved < MaxRaisedRequests
	}
	if len(cands) == 0 {
		return out, nil
	}
	all, err := r.m.st.SecondingRequests(ctx, rl.id, false)
	if err != nil {
		return out, err
	}
	for _, q := range all {

		if q.State != store.RequestFailed || q.Reason != ReasonNotWaiting {
			asked[q.Seconds] = true
		}
	}
	type order struct {
		removal bool
		batch   int64
		pos     int
		id      string
	}
	orderOf := func(id string) order {
		o := order{removal: removesAdmin(look(id).Fields()), batch: math.MaxInt64, pos: math.MaxInt, id: id}
		if row, ok := rl.state[id]; ok {
			o.batch, o.pos = row.Batch, row.Pos
		} else if p, ok := fresh[id]; ok {
			o.pos = p
		}
		return o
	}
	keys := make(map[string]order, len(cands))
	for _, id := range cands {
		keys[id] = orderOf(id)
	}
	sort.Slice(cands, func(i, j int) bool {
		a, b := keys[cands[i]], keys[cands[j]]
		switch {
		case a.removal != b.removal:
			return a.removal
		case a.batch != b.batch:
			return a.batch < b.batch
		case a.pos != b.pos:
			return a.pos < b.pos
		}
		return a.id < b.id
	})
	for _, id := range cands {
		if asked[id] {
			continue
		}
		v := look(id)
		f, signer := v.Fields(), v.Author()
		if k := [2]string{signer, f.Target}; removesAdmin(f) && !removing[k] {
			removing[k] = true
		} else if !free(signer) {
			continue
		} else {
			bySigner[signer]++
			total++
		}
		asked[id] = true
		q := store.Request{ID: r.newID(), Kind: string(f.Kind), Room: rl.id, Node: f.Target, Name: f.Name,
			Seconds: id, Action: actionOf(st, string(f.Kind), f.Target), Created: r.m.now(), State: store.RequestPending}
		if q.Action == ActionAdmitAdmin {
			q.History = f.History
		}
		q.Role = roleOf(q.Action)
		out.reqs = append(out.reqs, q)
	}
	return out, nil
}

func (r *Rooms) raiseWaiting(ctx context.Context, rl *roomLog) error {
	x, err := r.raise(ctx, rl, rl.st, rl.lookup(nil), nil, "")
	if err == nil && (len(x.reqs) > 0 || len(x.stale) > 0) {
		_, err = r.m.st.ApplyLog(ctx, store.LogBatch{Room: rl.id, Gen: rl.gen, Now: r.m.now(), Requests: x.reqs,
			Fail: x.stale, FailReason: ReasonNotWaiting})
		if err == nil {
			r.m.wakes.touch(rl.id)
		}
	}
	rl.raiseDue = err != nil
	return err
}

func (r *Rooms) newID() string {
	var b [16]byte
	r.m.rand(b[:])
	return "q_" + hex.EncodeToString(b[:])
}
