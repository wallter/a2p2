// The inviting computer's answer to an accept, and to the questions after it. The
// joining computer's part is joiner_accept.go.

package node

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"sort"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

const (
	ReasonTermsChanged = "the room changed since the preview, so its terms no longer hold; make a new invite"
	ReasonNotShown     = "the accept names a preview this machine did not show; make a new invite"
)

func (r *Rooms) shownID(rl *roomLog, inv store.Invite) string {
	return previewID(Preview{Room: rl.id, Label: rl.label, Create: rl.createID, Role: inv.Shown.Role,
		History: inv.Shown.History, Member: inv.Shown.Member, Admin: r.m.ID, Expires: inv.Expires})
}

func (s *JoinServer) accept(ctx context.Context, h string, key *core.PublicKey, q wire.JoinRequest, now time.Time) (wire.JoinReply, error) {
	r, from := s.r, key.NodeID()
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := s.r.m.hookAt("join:accept"); err != nil {
		return wire.JoinReply{}, err
	}
	st := r.m.st
	inv, err := st.GetInvite(ctx, h)
	if err != nil {
		return wire.JoinReply{}, err
	}
	if inv.State != store.InvitePreviewed || !inv.Undecided() {
		return s.phaseLocked(inv, from), nil
	}
	revoke := func(reason string) (wire.JoinReply, error) {
		if err := st.RevokeInvite(ctx, h); err != nil {
			return wire.JoinReply{}, err
		}
		slog.Info("invite revoked while a computer was joining", "room", inv.Room, "why", reason)
		return wire.JoinRefusal(wire.CodeRevoked), nil
	}
	rl := r.rooms[inv.Room]
	if rl == nil {
		return revoke(ReasonRoomGone)
	}
	if q.Terms != r.shownID(rl, inv) {
		return revoke(ReasonNotShown)
	}
	terms := effectiveTerms(rl.st, inv.Role, inv.History, from)
	if terms != inv.Shown {
		return revoke(ReasonTermsChanged)
	}
	var req store.Request
	if terms.Member {
		// The key was let in before and stays what it is, so there is nothing to decide. It gets the log, which a
		// pull would give it too, and the joiner learns the addresses of this machine from the invite.
		if !slices.Contains(rl.st.Admins, r.m.ID) {
			return revoke(members.ReasonNotAdmin)
		}
		req = store.Request{ID: r.newID(), Kind: string(core.EntryAdd), Action: ActionRejoin, Room: rl.id, Node: from, Name: q.Name,
			Role: terms.Role, History: terms.History, Created: now, State: store.RequestApproved, DecidedAt: now}
	} else {
		c := Change{Kind: core.EntryAdd, Target: from, Name: q.Name, History: inv.History}
		if inv.Role == RoleAdmin {

			c.Kind = core.EntryAdmin
			if len(rl.st.Admins) > 1 {
				c.Kind, c.Admin = core.EntryAdd, true
			}
		}
		if c, err = checkChange(c); err == nil {
			req, err = r.prepare(ctx, rl, c)
		}
	}
	var ue *UserError
	switch {
	case errors.As(err, &ue) && ue.Msg == ReasonTooMany:
		return limited(wire.JoinStatusServiceUnavailable, wire.CodeUnavailable, queueFullRetry), nil
	case errors.As(err, &ue):
		return revoke(ue.Msg)
	case err != nil:
		return wire.JoinReply{}, err
	}
	err = st.AcceptInvite(ctx, h, from, key.Bytes(), terms, req, r.m.now)
	switch {
	case errors.Is(err, store.ErrTooManyPending):

		return limited(wire.JoinStatusServiceUnavailable, wire.CodeUnavailable, queueFullRetry), nil
	case errors.Is(err, store.ErrInviteExpired):
		return wire.JoinRefusal(wire.CodeExpired), nil
	case errors.Is(err, store.ErrInviteTerms):
		return revoke(ReasonTermsChanged)
	case errors.Is(err, store.ErrInviteState):
		inv, err := st.GetInvite(ctx, h)
		if err != nil {
			return wire.JoinReply{}, err
		}
		return s.phaseLocked(inv, from), nil
	case err != nil:
		return wire.JoinReply{}, err
	}
	if terms.Member {
		return s.signedLocked(inv, from, 0), nil
	}
	if inv.Allowance != "" {

		if err := r.approveAllowed(ctx, rl, withRequest(inv, req.ID), false); err != nil {
			slog.Warn("join not approved by its setup permission; it waits for a person", "room", rl.id, "request", req.ID, "err", err)
		}
	}
	return wire.NewJoinReply(wire.JoinStatusAccepted, wire.JoinAnswer{State: wire.JoinStateAccepted, RetryMS: JoinRetry.Milliseconds()}), nil
}

func withRequest(inv store.Invite, id string) store.Invite {
	inv.Request = id
	return inv
}

func (s *JoinServer) phaseLocked(inv store.Invite, from string) wire.JoinReply {
	if invitePhase(inv) == wire.JoinStateSigned {
		return s.signedLocked(inv, from, 0)
	}
	return s.phase(inv, from, 0)
}

func (s *JoinServer) signed(inv store.Invite, from string, after int64) wire.JoinReply {
	s.r.mu.Lock()
	defer s.r.mu.Unlock()
	return s.signedLocked(inv, from, after)
}

func (s *JoinServer) signedLocked(inv store.Invite, from string, after int64) wire.JoinReply {
	r := s.r
	rl := r.rooms[inv.Room]
	if rl == nil {
		return wire.JoinRefusal(wire.CodeRevoked)
	}
	if !slices.Contains(rl.st.Members, from) {
		return wire.JoinRefusal(wire.CodeRemoved)
	}
	a := wire.JoinAnswer{State: wire.JoinStateSigned, Room: &wire.JoinRoom{ID: rl.id, Label: rl.label, Create: rl.createID}}
	size := 0
	for _, id := range arrivalOrder(rl) {
		at := rl.state[id].Arrival
		if at <= after {
			continue
		}
		w := rl.ents[id].Wire()
		if size += len(w) + 1; len(a.Entries) == wire.MaxJoinEntries || size > maxJoinPageBytes && len(a.Entries) > 0 {
			a.More = true
			break
		}
		a.Entries = append(a.Entries, json.RawMessage(w))
		a.Next = at
	}
	if !a.More {
		a.Heads = acceptedHeads(rl)
	}
	return wire.NewJoinReply(wire.JoinStatusOK, a)
}

func arrivalOrder(rl *roomLog) []string {
	ids := sortedIDs(rl.state)
	sort.SliceStable(ids, func(i, j int) bool { return rl.state[ids[i]].Arrival < rl.state[ids[j]].Arrival })
	return ids
}

func acceptedHeads(rl *roomLog) []string {
	parent := map[string]bool{}
	for id, row := range rl.state {
		if row.State == store.LogAccepted {
			for _, p := range rl.ents[id].Fields().Parents {
				parent[p] = true
			}
		}
	}
	var out []string
	for _, id := range sortedIDs(rl.state) {
		if rl.state[id].State == store.LogAccepted && !parent[id] {
			out = append(out, id)
		}
	}
	return out
}
