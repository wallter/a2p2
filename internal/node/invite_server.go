package node

// The join server: JoinServer, its rate limits, Handle, and the
// open and preview phases of the exchange.

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

// ---- the server ----

// JoinServer answers POST /p/v3/join for a machine's rooms.
type JoinServer struct {
	r       *Rooms
	name    string // this machine's name, given in previews (SetName)
	mu      sync.Mutex
	opens   map[string][]time.Time // per key that presented a valid proof, its requests in the last minute
	unknown *Recent[[]time.Time]   // per source group, polls by hash charged in the last minute
	// getInvite looks an invite up by its hash; a field only so that a
	// test can hold lookups in flight.
	getInvite func(context.Context, string) (store.Invite, error)
}

// NewJoinServer serves the join exchange for r's rooms.
func NewJoinServer(r *Rooms) *JoinServer {
	return &JoinServer{r: r, opens: map[string][]time.Time{}, unknown: NewRecent[[]time.Time](maxOpenSources),
		getInvite: r.m.st.GetInvite}
}

// SetName sets the name previews give for this machine (display only);
// one that is not a valid label is not given.
func (s *JoinServer) SetName(name string) {
	if !core.ValidLabel(name) {
		name = ""
	}
	s.mu.Lock()
	s.name = name
	s.mu.Unlock()
}

func lastMinute(ts []time.Time, now time.Time) []time.Time {
	return slices.DeleteFunc(ts, func(t time.Time) bool { return !now.Before(t.Add(time.Minute)) })
}

// allow counts a request from key, which presented a valid proof; at
// OpensPerMinute in the last minute it refuses and says when the oldest
// leaves the window. While the table is full, a key not in it is refused,
// so new keys never push out live ones.
func (s *JoinServer) allow(source string, now time.Time) (bool, time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ts, known := s.opens[source]
	ts = lastMinute(ts, now)
	if len(ts) >= OpensPerMinute {
		s.opens[source] = ts
		return false, ts[0].Add(time.Minute).Sub(now)
	}
	if !known && len(s.opens) >= maxOpenSources {
		for k, v := range s.opens {
			if len(lastMinute(v, now)) == 0 {
				delete(s.opens, k)
			}
		}
		if len(s.opens) >= maxOpenSources {
			return false, time.Minute
		}
	}
	s.opens[source] = append(ts, now)
	return true, 0
}

// takeUnknown charges one poll by hash from group (SourceGroup) that
// named an invite not held here. It reports false, charging nothing,
// when the group's budget of the last minute is spent. Only polls whose
// invite was not found are charged, after the lookup, so a poll for an
// invite held here is never refused by it. Each group has its own budget,
// so one cannot refuse another; while the table is full, the group
// charged least recently is forgotten, in constant time.
func (s *JoinServer) takeUnknown(group string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	ts := s.unknown.Use(group)
	*ts = lastMinute(*ts, now)
	if len(*ts) >= unknownPolls {
		return false
	}
	*ts = append(*ts, now)
	return true
}

// Handle answers one join request. key is the requester's composite key
// as the transport authenticated it in the TLS handshake (never a field of
// the request); its node id is the requester. source is its network
// address (the peer layer limits requests by its group, SourceGroup).
// Neither the secret nor the proof appears in what is logged or answered.
//
// Every request names the invite by its id. Open and accept carry a proof
// (core.JoinProof) that is checked, in constant time, against the secret
// held for the invite; once the invite is accepted, revoked or expired,
// the secret is gone and only the key the invite is bound to is heard.
// Poll carries no proof and is accepted only from the bound key; polls
// naming an unknown invite from one source group share one budget,
// charged after the lookup, and once it is spent they are answered 429
// instead of bad_secret. A key that presented a valid proof is limited to
// 10 requests a minute. Accept needs a preview: it carries terms, the
// preview's identifier.
//
// The requester's key is kept only with an invite it opened or accepted
// with a valid proof, bound to it (D78): refused requests retain nothing.
func (s *JoinServer) Handle(ctx context.Context, key *core.PublicKey, source string, body []byte) JoinReply {
	q, bad := decodeJoinRequest(body)
	if bad != "" {
		return badJoin(bad)
	}
	if key == nil || !core.ValidNode(key.NodeID()) {
		return joinRefusal(CodeBadSecret)
	}
	now, group := s.r.m.now(), SourceGroup(source)
	rp, err := s.serve(ctx, key, group, q, now)
	if err != nil {
		return limited(http.StatusServiceUnavailable, CodeUnavailable, JoinRetry)
	}
	return rp
}

// proved reports whether proof is the join proof of inv's secret for the
// joiner from and this machine. With the secret gone, no proof is
// computed or compared: an invite past accept (accepted, decided, revoked
// or expired) hears its bound key alone, which needs no proof, and one
// still issued or previewed refuses outright.
func (s *JoinServer) proved(inv store.Invite, from, proof string) bool {
	if inv.Secret == "" {
		return inv.State != store.InviteIssued && inv.State != store.InvitePreviewed &&
			inv.BoundKey != "" && inv.BoundKey == from
	}
	b, err := hex.DecodeString(inv.Secret)
	if err != nil || len(b) != core.TokenSecretBytes {
		return false
	}
	var secret [core.TokenSecretBytes]byte
	copy(secret[:], b)
	return core.CheckJoinProof(secret, from, s.r.m.ID, proof)
}

func limited(status int, code string, wait time.Duration) JoinReply {
	rp := joinReply(status, JoinAnswer{Error: code})
	rp.RetryAfter = wait
	return rp
}

func (s *JoinServer) serve(ctx context.Context, key *core.PublicKey, group string, q JoinRequest, now time.Time) (JoinReply, error) {
	st := s.r.m.st
	from, h := key.NodeID(), q.Invite
	// The credential first: nothing is written for one not held here.
	// A poll is looked up before its group's budget for unknown
	// invites is charged, so a joiner resuming a held invite is never
	// refused by what others in its group spent (the peer layer bounds
	// the lookups of each source).
	inv, err := s.getInvite(ctx, h)
	switch {
	case errors.Is(err, store.ErrNotFound) && q.Op == JoinPoll && !s.takeUnknown(group, now):
		return limited(http.StatusTooManyRequests, CodeRateLimited, time.Minute), nil
	case errors.Is(err, store.ErrNotFound):
		return joinRefusal(CodeBadSecret), nil
	case err != nil:
		return JoinReply{}, err
	case inv.BoundKey != "" && inv.BoundKey != from, inv.BoundKey == "" && q.Op == JoinPoll:
		return joinRefusal(CodeBadSecret), nil
	}
	if q.Op != JoinPoll {
		if !s.proved(inv, from, q.Proof) {
			// An unbound invite whose secret is gone has expired (or
			// been swept at expiry): say so, as to its holder before.
			if inv.Secret == "" && inv.BoundKey == "" && (inv.State == store.InviteExpired || !now.Before(inv.Expires)) {
				return joinRefusal(CodeExpired), nil
			}
			return joinRefusal(CodeBadSecret), nil
		}
		// The key presented a valid proof: only such keys enter this
		// table (the peer layer limits every request by source address).
		if ok, wait := s.allow(from, now); !ok {
			return limited(http.StatusTooManyRequests, CodeRateLimited, wait), nil
		}
	}
	if inv.Undecided() && !now.Before(inv.Expires) {
		if inv, err = st.ExpireInvite(ctx, h, now); err != nil {
			return JoinReply{}, err
		}
	}
	switch inv.State {
	case store.InviteIssued:
		switch q.Op {
		case JoinPoll:
			return joinRefusal(CodeBadSecret), nil
		case JoinAccept:
			return badJoin("accept needs a preview: open the invite first"), nil
		}
		return s.open(ctx, inv, key, q)
	case store.InvitePreviewed:
		switch q.Op {
		case JoinOpen:
			return s.open(ctx, inv, key, q)
		case JoinAccept:
			return s.accept(ctx, h, key, q, now)
		}
		return s.preview(inv, inv.Shown), nil
	}
	return s.phase(inv, from, q.After), nil
}

// phase answers an invite that is accepted or decided: 202, signed,
// or the refusal code.
func (s *JoinServer) phase(inv store.Invite, from string, after int64) JoinReply {
	switch p := invitePhase(inv); p {
	case JoinStateSigned:
		return s.signed(inv, from, after)
	case JoinStateAccepted:
		return joinReply(http.StatusAccepted, JoinAnswer{State: JoinStateAccepted, RetryMS: JoinRetry.Milliseconds()})
	case CodeExpired, CodeDeclined, CodeRevoked:
		return joinRefusal(p)
	}
	return joinRefusal(CodeRevoked)
}

// invitePhase is the state of PROTOCOL 5.3 an invite is in, or the
// refusal code once refused or expired.
func invitePhase(inv store.Invite) string {
	switch {
	case inv.RequestState == store.RequestApproved:
		return JoinStateSigned
	case inv.State == store.InviteExpired:
		return CodeExpired
	case inv.State == store.InviteRevoked:
		return CodeRevoked
	case inv.RequestState == store.RequestDeclined:
		return CodeDeclined
	case inv.RequestState == store.RequestFailed && inv.RequestReason == store.ReasonInviteExpired:
		return CodeExpired
	case inv.RequestState == store.RequestFailed:
		return CodeRevoked
	}
	return inv.State
}

// effectiveTerms are what an invite gives key in state st: for a machine
// that is a member now, the role and history permission it has (nothing
// is signed for it); otherwise the invite's.
func effectiveTerms(st members.State, role string, history bool, key string) store.Terms {
	if !slices.Contains(st.Members, key) {
		return store.Terms{Role: role, History: history}
	}
	t := store.Terms{Member: true, Role: RoleMember, History: st.Permissions[key].All}
	if slices.Contains(st.Admins, key) {
		t.Role = RoleAdmin
	}
	return t
}

// open binds and previews, recording the terms shown and the key; the
// store reads the clock inside its transaction.
func (s *JoinServer) open(ctx context.Context, inv store.Invite, key *core.PublicKey, q JoinRequest) (JoinReply, error) {
	r, from := s.r, key.NodeID()
	r.mu.Lock()
	rl := r.rooms[inv.Room]
	var terms store.Terms
	if rl != nil {
		terms = effectiveTerms(rl.st, inv.Role, inv.History, from)
	}
	r.mu.Unlock()
	if rl == nil {
		return joinRefusal(CodeRevoked), nil
	}
	if err := hookAt("join:open"); err != nil { // tests: a permission ends while the open is under way
		return JoinReply{}, err
	}
	may := func(a store.Allowance, now time.Time) error { return mayOpen(a, from, now) }
	permission := inv.Allowance
	inv, err := r.m.st.OpenInvite(ctx, inv.SecretHash, from, key.Bytes(), q.Name, q.Addrs, terms, r.m.now, may)
	var no *AllowRefused
	switch {
	case errors.As(err, &no):
		return joinRefusal(r.openRefused(ctx, permission, err)), nil
	case errors.Is(err, store.ErrInviteBound):
		return joinRefusal(CodeBadSecret), nil
	case errors.Is(err, store.ErrInviteExpired):
		return joinRefusal(CodeExpired), nil
	case err != nil:
		return JoinReply{}, err
	case inv.State != store.InvitePreviewed:
		return s.phase(inv, from, 0), nil
	}
	return s.preview(inv, terms), nil
}

func (s *JoinServer) preview(inv store.Invite, t store.Terms) JoinReply {
	r := s.r
	s.mu.Lock()
	name := s.name
	s.mu.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	rl := r.rooms[inv.Room]
	if rl == nil {
		return joinRefusal(CodeRevoked)
	}
	return joinReply(http.StatusOK, JoinAnswer{State: JoinStatePreviewed,
		Room: &JoinRoom{ID: rl.id, Label: rl.label, Create: rl.createID},
		Role: t.Role, History: t.History, Member: t.Member, Admin: r.m.ID, AdminName: name, Expires: joinTime(inv.Expires)})
}
