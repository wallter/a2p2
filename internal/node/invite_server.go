package node

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

type JoinServer struct {
	r       *Rooms
	name    string
	mu      sync.Mutex
	opens   map[string][]time.Time
	unknown *addrbook.Recent[[]time.Time]

	getInvite func(context.Context, string) (store.Invite, error)
}

func NewJoinServer(r *Rooms) *JoinServer {
	return &JoinServer{r: r, opens: map[string][]time.Time{}, unknown: addrbook.NewRecent[[]time.Time](maxOpenSources),
		getInvite: r.m.st.GetInvite}
}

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

func (s *JoinServer) allow(source string, now time.Time) (bool, time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ts, known := s.opens[source]
	ts = lastMinute(ts, now)
	if len(ts) >= wire.OpensPerMinute {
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

func (s *JoinServer) Handle(ctx context.Context, key *core.PublicKey, source string, body []byte) wire.JoinReply {
	q, bad := wire.DecodeJoinRequest(body)
	if bad != "" {
		return wire.BadJoin(bad)
	}
	if key == nil || !core.ValidNode(key.NodeID()) {
		return wire.JoinRefusal(wire.CodeBadSecret)
	}
	now, group := s.r.m.now(), addrbook.SourceGroup(source)
	rp, err := s.serve(ctx, key, group, q, now)
	if err != nil {
		return limited(wire.JoinStatusServiceUnavailable, wire.CodeUnavailable, JoinRetry)
	}
	return rp
}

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

func limited(status int, code string, wait time.Duration) wire.JoinReply {
	rp := wire.NewJoinReply(status, wire.JoinAnswer{Error: code})
	rp.RetryAfter = wait
	return rp
}

func (s *JoinServer) serve(ctx context.Context, key *core.PublicKey, group string, q wire.JoinRequest, now time.Time) (wire.JoinReply, error) {
	st := s.r.m.st
	from, h := key.NodeID(), q.Invite

	inv, err := s.getInvite(ctx, h)
	switch {
	case errors.Is(err, store.ErrNotFound) && q.Op == wire.JoinPoll && !s.takeUnknown(group, now):
		return limited(wire.JoinStatusTooManyRequests, wire.CodeRateLimited, time.Minute), nil
	case errors.Is(err, store.ErrNotFound):
		return wire.JoinRefusal(wire.CodeBadSecret), nil
	case err != nil:
		return wire.JoinReply{}, err
	case inv.BoundKey != "" && inv.BoundKey != from, inv.BoundKey == "" && q.Op == wire.JoinPoll:
		return wire.JoinRefusal(wire.CodeBadSecret), nil
	}
	if q.Op != wire.JoinPoll {
		if !s.proved(inv, from, q.Proof) {

			if inv.Secret == "" && inv.BoundKey == "" && (inv.State == store.InviteExpired || !now.Before(inv.Expires)) {
				return wire.JoinRefusal(wire.CodeExpired), nil
			}
			return wire.JoinRefusal(wire.CodeBadSecret), nil
		}

		if ok, wait := s.allow(from, now); !ok {
			return limited(wire.JoinStatusTooManyRequests, wire.CodeRateLimited, wait), nil
		}
	}
	if inv.Undecided() && !now.Before(inv.Expires) {
		if inv, err = st.ExpireInvite(ctx, h, now); err != nil {
			return wire.JoinReply{}, err
		}
	}
	switch inv.State {
	case store.InviteIssued:
		switch q.Op {
		case wire.JoinPoll:
			return wire.JoinRefusal(wire.CodeBadSecret), nil
		case wire.JoinAccept:
			return wire.BadJoin("accept needs a preview: open the invite first"), nil
		}
		return s.open(ctx, inv, key, q)
	case store.InvitePreviewed:
		switch q.Op {
		case wire.JoinOpen:
			return s.open(ctx, inv, key, q)
		case wire.JoinAccept:
			return s.accept(ctx, h, key, q, now)
		}
		return s.preview(inv, inv.Shown), nil
	}
	return s.phase(inv, from, q.After), nil
}

func (s *JoinServer) phase(inv store.Invite, from string, after int64) wire.JoinReply {
	switch p := invitePhase(inv); p {
	case wire.JoinStateSigned:
		return s.signed(inv, from, after)
	case wire.JoinStateAccepted:
		return wire.NewJoinReply(wire.JoinStatusAccepted, wire.JoinAnswer{State: wire.JoinStateAccepted, RetryMS: JoinRetry.Milliseconds()})
	case wire.CodeExpired, wire.CodeDeclined, wire.CodeRevoked:
		return wire.JoinRefusal(p)
	}
	return wire.JoinRefusal(wire.CodeRevoked)
}

func invitePhase(inv store.Invite) string {
	switch {
	case inv.RequestState == store.RequestApproved:
		return wire.JoinStateSigned
	case inv.State == store.InviteExpired:
		return wire.CodeExpired
	case inv.State == store.InviteRevoked:
		return wire.CodeRevoked
	case inv.RequestState == store.RequestDeclined:
		return wire.CodeDeclined
	case inv.RequestState == store.RequestFailed && inv.RequestReason == store.ReasonInviteExpired:
		return wire.CodeExpired
	case inv.RequestState == store.RequestFailed:
		return wire.CodeRevoked
	}
	return inv.State
}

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

func (s *JoinServer) open(ctx context.Context, inv store.Invite, key *core.PublicKey, q wire.JoinRequest) (wire.JoinReply, error) {
	r, from := s.r, key.NodeID()
	r.mu.Lock()
	rl := r.rooms[inv.Room]
	var terms store.Terms
	if rl != nil {
		terms = effectiveTerms(rl.st, inv.Role, inv.History, from)
	}
	r.mu.Unlock()
	if rl == nil {
		return wire.JoinRefusal(wire.CodeRevoked), nil
	}
	if err := s.r.m.hookAt("join:open"); err != nil {
		return wire.JoinReply{}, err
	}
	may := func(a store.Allowance, now time.Time) error { return mayOpen(a, from, now) }
	permission := inv.Allowance
	inv, err := r.m.st.OpenInvite(ctx, inv.SecretHash, from, key.Bytes(), terms, r.m.now, may)
	var no *AllowRefused
	switch {
	case errors.As(err, &no):
		return wire.JoinRefusal(r.openRefused(ctx, permission, err)), nil
	case errors.Is(err, store.ErrInviteBound):
		return wire.JoinRefusal(wire.CodeBadSecret), nil
	case errors.Is(err, store.ErrInviteExpired):
		return wire.JoinRefusal(wire.CodeExpired), nil
	case err != nil:
		return wire.JoinReply{}, err
	case inv.State != store.InvitePreviewed:
		return s.phase(inv, from, 0), nil
	}
	return s.preview(inv, terms), nil
}

func (s *JoinServer) preview(inv store.Invite, t store.Terms) wire.JoinReply {
	r := s.r
	s.mu.Lock()
	name := s.name
	s.mu.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	rl := r.rooms[inv.Room]
	if rl == nil {
		return wire.JoinRefusal(wire.CodeRevoked)
	}
	return wire.NewJoinReply(wire.JoinStatusOK, wire.JoinAnswer{State: wire.JoinStatePreviewed,
		Room: &wire.JoinRoom{ID: rl.id, Label: rl.label, Create: rl.createID},
		Role: t.Role, History: t.History, Member: t.Member, Admin: r.m.ID, AdminName: name, Expires: joinTime(inv.Expires)})
}
