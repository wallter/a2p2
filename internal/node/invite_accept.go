package node

// Accepting a join: the reasons an accept revokes an invite,
// accept raising the request for a person, and the signed answers.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// Reasons an accept revokes an invite.
const (
	ReasonTermsChanged = "the room changed since the preview, so its terms no longer hold; make a new invite"
	ReasonNotShown     = "the accept names a preview this machine did not show; make a new invite"
)

// shownID is the identifier of the preview this machine last showed for
// inv, as previewID computes it on the joiner.
func (r *Rooms) shownID(rl *roomLog, inv store.Invite) string {
	return previewID(Preview{Room: rl.id, Label: rl.label, Create: rl.createID, Role: inv.Shown.Role,
		History: inv.Shown.History, Member: inv.Shown.Member, Admin: r.m.ID, Expires: inv.Expires})
}

// accept raises the request for a person (DESIGN section 7) through
// the path Propose uses, and moves the invite to accepted with it, in one
// transaction, if the accept names the preview last shown to its key and
// the terms it showed still hold. An invite accepted or decided meanwhile
// is answered as it now stands. Expiry is judged by the clock read inside
// that transaction.
func (s *JoinServer) accept(ctx context.Context, h string, key *core.PublicKey, q JoinRequest, now time.Time) (JoinReply, error) {
	r, from := s.r, key.NodeID()
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := hookAt("join:accept"); err != nil { // tests: time passes while the accept waited for the room
		return JoinReply{}, err
	}
	st := r.m.st
	inv, err := st.GetInvite(ctx, h)
	if err != nil {
		return JoinReply{}, err
	}
	if inv.State != store.InvitePreviewed || !inv.Undecided() {
		return s.phaseLocked(inv, from), nil
	}
	revoke := func(reason string) (JoinReply, error) {
		if err := st.RevokeInvite(ctx, h, reason); err != nil {
			return JoinReply{}, err
		}
		return joinRefusal(CodeRevoked), nil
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
		// Still a member (it left locally, or was restored from a copy):
		// no shortcut, but no new grant either; the request names the
		// role and history it has, which approval must still find.
		req, err = r.prepared(ctx, rl, store.Request{Kind: string(core.EntryAdd), Action: ActionRejoin, Room: rl.id,
			Node: from, Name: q.Name, Role: terms.Role, History: terms.History, Created: now, State: store.RequestPending}, terms.History)
	} else {
		c := Change{Kind: core.EntryAdd, Target: from, Name: q.Name, History: inv.History}
		if inv.Role == RoleAdmin {
			// One admin so far: one admin entry admits and promotes [M4].
			// More: the add, and this machine's admin entry, which waits
			// for a second admin (the third admin, T9).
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
		return limited(http.StatusServiceUnavailable, CodeUnavailable, queueFullRetry), nil
	case errors.As(err, &ue):
		return revoke(ue.Msg)
	case err != nil:
		return JoinReply{}, err
	}
	err = st.AcceptInvite(ctx, h, from, key.Bytes(), q.Name, q.Addrs, terms, req, r.m.now)
	switch {
	case errors.Is(err, store.ErrTooManyPending):
		// Filled meanwhile, by a send with files (prepared's budget).
		return limited(http.StatusServiceUnavailable, CodeUnavailable, queueFullRetry), nil
	case errors.Is(err, store.ErrInviteExpired):
		return joinRefusal(CodeExpired), nil
	case errors.Is(err, store.ErrInviteTerms):
		return revoke(ReasonTermsChanged)
	case errors.Is(err, store.ErrInviteState):
		inv, err := st.GetInvite(ctx, h)
		if err != nil {
			return JoinReply{}, err
		}
		return s.phaseLocked(inv, from), nil
	case err != nil:
		return JoinReply{}, err
	}
	if inv.Allowance != "" {
		// Accepted, whatever follows: a join the permission does not cover
		// waits for a person, and the joiner polls for the outcome either way.
		if err := r.approveAllowed(ctx, rl, withRequest(inv, req.ID), false); err != nil {
			slog.Warn("join not approved by its setup permission; it waits for a person", "room", rl.id, "request", req.ID, "err", err)
		}
	}
	return joinReply(http.StatusAccepted, JoinAnswer{State: JoinStateAccepted, RetryMS: JoinRetry.Milliseconds()}), nil
}

// withRequest is inv as the accept that raised request id left it.
func withRequest(inv store.Invite, id string) store.Invite {
	inv.Request = id
	return inv
}

// phaseLocked is phase with r.mu held.
func (s *JoinServer) phaseLocked(inv store.Invite, from string) JoinReply {
	if invitePhase(inv) == JoinStateSigned {
		return s.signedLocked(inv, from, 0)
	}
	return s.phase(inv, from, 0)
}

// signed is the answer once a person approved, while from is a member
// (removed after): the room's log in the order this machine stored it,
// after position after.
func (s *JoinServer) signed(inv store.Invite, from string, after int64) JoinReply {
	s.r.mu.Lock()
	defer s.r.mu.Unlock()
	return s.signedLocked(inv, from, after)
}

// signedLocked pages every entry the room keeps (accepted, held, refused
// as evidence, and invalid ones kept for replay) by arrival position: a
// number the store allocates once per stored entry and never reuses. A
// page holds the entries after position after, and next is its last
// entry's position, which the joiner sends back. An entry dropped between
// polls frees no position, so nothing is skipped; one stored later has a
// larger position. The last page carries this machine's accepted heads,
// which the joiner must end up accepting.
func (s *JoinServer) signedLocked(inv store.Invite, from string, after int64) JoinReply {
	r := s.r
	rl := r.rooms[inv.Room]
	if rl == nil {
		return joinRefusal(CodeRevoked)
	}
	if !slices.Contains(rl.st.Members, from) {
		return joinRefusal(CodeRemoved)
	}
	a := JoinAnswer{State: JoinStateSigned, Room: &JoinRoom{ID: rl.id, Label: rl.label, Create: rl.createID}}
	size := 0
	for _, id := range arrivalOrder(rl) {
		at := rl.state[id].Arrival
		if at <= after {
			continue
		}
		w := rl.ents[id].Wire()
		if size += len(w) + 1; len(a.Entries) == MaxJoinEntries || size > maxJoinPageBytes && len(a.Entries) > 0 {
			a.More = true
			break
		}
		a.Entries = append(a.Entries, json.RawMessage(w))
		a.Next = at
	}
	if !a.More {
		a.Heads = acceptedHeads(rl)
	}
	return joinReply(http.StatusOK, a)
}

// arrivalOrder is rl's kept entries by arrival position.
func arrivalOrder(rl *roomLog) []string {
	ids := sortedIDs(rl.state)
	sort.SliceStable(ids, func(i, j int) bool { return rl.state[ids[i]].Arrival < rl.state[ids[j]].Arrival })
	return ids
}

// acceptedHeads are rl's accepted entries that no accepted entry names as
// a parent, sorted.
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
