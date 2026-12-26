package node

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

const (
	JoinInviteTTL  = 30 * time.Minute
	JoinRetry      = 5 * time.Second
	JoinRetryMax   = 60 * time.Second
	maxOpenSources = 4096
	unknownPolls   = 10
	queueFullRetry = 60 * time.Second
)

var maxJoinPageBytes = 8 << 20

const (
	RoleMember = "member"
	RoleAdmin  = "admin"
)

type Invitation struct {
	Token   string
	Expires time.Time
	Room    string
	Role    string
	History bool
}

func (r *Rooms) Invite(ctx context.Context, room, role string, history bool, addrs []string) (Invitation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	inv, text, err := r.draftInvite(room, role, history, addrs)
	if err != nil {
		return Invitation{}, err
	}
	if err := r.m.st.CreateInvite(ctx, inv); err != nil {
		return Invitation{}, err
	}
	return Invitation{Token: text, Expires: inv.Expires, Room: room, Role: inv.Role, History: history}, nil
}

func (r *Rooms) draftInvite(room, role string, history bool, addrs []string) (store.Invite, string, error) {
	rl, err := r.room(room)
	if err != nil {
		return store.Invite{}, "", err
	}
	if !slices.Contains(rl.st.Admins, r.m.ID) {
		return store.Invite{}, "", codedErr(ErrorNotAllowed, "only an admin of the room can invite")
	}
	switch role {
	case RoleMember, RoleAdmin:
	case "":

		role = RoleMember
	default:
		return store.Invite{}, "", userErr("role is member or admin")
	}
	fp, _ := core.KeyFingerprint(r.m.ID)
	tok := core.Token{Fingerprint: fp, Addrs: slices.Clone(addrs)}
	r.m.rand(tok.Secret[:])
	text, err := core.EncodeToken(tok)
	if err != nil {
		return store.Invite{}, "", userErr("cannot make the invite: %v", err)
	}
	now := r.m.now()
	return store.Invite{SecretHash: secretHash(tok.Secret), Secret: hex.EncodeToString(tok.Secret[:]), Room: room,
		Role: role, History: history, Created: now, Expires: now.Add(JoinInviteTTL)}, text, nil
}

// InviteFate is what became of an invite made here: the request it led to, if
// any, and its state, or else the invite's own. An empty state is an invite that
// waits for its computer.
type InviteFate struct{ Request, State, Reason string }

func (s *Surface) InviteFate(ctx context.Context, token string) (InviteFate, error) {
	tok, err := core.DecodeToken(token)
	if err != nil {
		return InviteFate{}, userErr("%v", err)
	}
	if _, err := s.m.st.ExpireInvites(ctx, s.m.now()); err != nil {
		return InviteFate{}, err
	}
	inv, err := s.m.st.GetInvite(ctx, secretHash(tok.Secret))
	switch {
	case errors.Is(err, store.ErrNotFound):
		return InviteFate{}, codedErr(ErrorNotFound, "this computer did not make that invite")
	case err != nil:
		return InviteFate{}, err
	case inv.Request != "":
		return InviteFate{Request: inv.Request, State: inv.RequestState, Reason: inv.RequestReason}, nil
	case inv.State == store.InviteExpired, inv.State == store.InviteRevoked:
		return InviteFate{State: inv.State}, nil
	}
	return InviteFate{}, nil
}

func secretHash(secret [core.TokenSecretBytes]byte) string {
	h := sha512.Sum384(secret[:])
	return hex.EncodeToString(h[:])
}

func (r *Rooms) inviteOf(ctx context.Context, q store.Request, now time.Time) (invited, expired bool, err error) {
	inv, err := r.m.st.InviteByRequest(ctx, q.ID)
	if errors.Is(err, store.ErrNotFound) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	if now.Before(inv.Expires) {
		return true, false, nil
	}
	_, err = r.m.st.ExpireInvites(ctx, now)
	return true, true, err
}
