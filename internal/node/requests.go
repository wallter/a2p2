package node

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"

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
	pending, err := r.pending(ctx, rl.id)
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
	return r.pending(ctx, "")
}

func (r *Rooms) newID() string {
	var b [16]byte
	r.m.rand(b[:])
	return "q_" + hex.EncodeToString(b[:])
}
