package node

// Invites and the admin's side of the join exchange (DESIGN section 7,
// PROTOCOL section 5, requirements T3, T9, P3). An admin issues a
// token; the joiner opens it (the invite binds to the joiner's key and the
// admin answers with a preview), accepts it after a person on the joiner
// confirmed (which raises a request for a person here, through the same
// path as Propose), and polls; once a person here approves, Confirm stores
// the approval and the signed grant in one transaction and poll returns
// the room's accepted log. Exercised only by its own tests until the
// surfaces switch over. This file holds the invite and the exchange's
// wire; the join server is in invite_server.go and accepting the join in
// invite_accept.go.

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

// JoinVersion is the protocol version of a join request.
const JoinVersion = 3

// Join limits and timing (PROTOCOL 5.1 to 5.3).
const (
	JoinInviteTTL      = 30 * time.Minute
	JoinRetry          = 5 * time.Second  // retry_ms while accepted
	JoinRetryMax       = 60 * time.Second // the joiner's back-off cap
	OpensPerMinute     = 10               // open requests per source address
	MaxJoinEntries     = 256              // entries in one signed answer
	MaxJoinRequestSize = 16 << 10         // a join request body, in bytes
	maxOpenSources     = 4096             // sources the open limiter remembers
	unknownPolls       = 10               // polls naming an unknown invite, a minute, per source group
	queueFullRetry     = 60 * time.Second // Retry-After when too many requests wait
)

// maxJoinPageBytes bounds the entries of one signed answer, so 256 entries
// near the entry size limit still fit a response; tests lower it.
var maxJoinPageBytes = 8 << 20

// Operations, states and refusal codes of PROTOCOL 5.2 and 5.3.
const (
	JoinOpen   = "open"
	JoinAccept = "accept"
	JoinPoll   = "poll"

	JoinStatePreviewed = "previewed"
	JoinStateAccepted  = "accepted"
	JoinStateSigned    = "signed"
	JoinStateRefused   = "refused"
	JoinStateExpired   = "expired"
	JoinStateRemoved   = "removed"

	CodeBadSecret   = "bad_secret"
	CodeDeclined    = "declined"
	CodeRevoked     = "revoked"
	CodeExpired     = "expired"
	CodeRemoved     = "removed"
	CodeRateLimited = "rate_limited"
	CodeWrongKey    = "wrong_key"
)

// Roles an invite grants.
const (
	RoleMember = "member"
	RoleAdmin  = "admin"
)

// Invitation is what Invite returns: the token to hand to the joiner.
type Invitation struct {
	Token   string
	Expires time.Time
	Room    string
	Role    string
	History bool
}

// Invite issues a single-use invite to room, valid for JoinInviteTTL. This
// machine must be an admin of the room. role is RoleMember, RoleAdmin, or
// empty for the default: the first three machines of a room are its admins
// (DESIGN section 7, T9), so while the room has fewer than three
// members the invite is for an admin. Without history the joiner may not
// read what was said before its grant. addrs are where joiners reach this
// machine (1 to 8 host:port and, among them, at most 2 https:// link URLs,
// given by the caller, which knows whether networking is on). The secret is stored, beside its SHA-384 (the
// invite's id), only while the invite can be opened (D78): requests carry
// a proof made with it, which the admin must check.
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

// draftInvite checks that this machine may invite to room and makes the
// invite and its token, with a fresh secret; nothing is stored. r.mu is
// held.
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
		// a member unless --admin (D113): an admin is a key that can
		// change the room, and two admins can never remove each other
		role = RoleMember
	default:
		return store.Invite{}, "", userErr("role is member or admin")
	}
	fp, _ := core.KeyFingerprint(r.m.ID)
	tok := core.Token{Fingerprint: fp}
	tok.Addrs, tok.Links = core.SplitAddrs(addrs)
	r.m.rand(tok.Secret[:])
	text, err := core.EncodeToken(tok)
	if err != nil {
		return store.Invite{}, "", userErr("cannot make the invite: %v", err)
	}
	now := r.m.now()
	return store.Invite{SecretHash: secretHash(tok.Secret), Secret: hex.EncodeToString(tok.Secret[:]), Room: room,
		Role: role, History: history, Created: now, Expires: now.Add(JoinInviteTTL)}, text, nil
}

// secretHash is how both sides name an invite: hex SHA-384 of the secret.
func secretHash(secret [core.TokenSecretBytes]byte) string {
	h := sha512.Sum384(secret[:])
	return hex.EncodeToString(h[:])
}

// inviteOf, for Confirm, reports whether request q was raised by an
// invite's accept, and whether that invite has expired by now; if so the
// invite is recorded expired and the request failed, in one transaction,
// and nothing is signed.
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
