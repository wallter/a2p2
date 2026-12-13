package node

// JoinPreview: opening an invite, the addresses and links of its admin
// machine, and the preview a person confirms.

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// JoinPreview opens the invite in token: it checks the admin's key against
// the token's fingerprint before sending anything (a mismatch stops with
// ErrWrongKey), sends the invite id and a proof (never the secret), and returns the preview for a person to
// confirm. The invite is now bound to this machine's key. An invite this
// machine finished with is refused here (ErrInviteUsed); one it approved
// and is still waiting on may be previewed again, but only on the terms
// approved (ErrTermsChanged). A refusal is a *JoinRefused.
//
// links: a person here was shown the token's link URLs and agreed that
// they may be dialled (the CLI names them and asks before the preview).
// Without it they are left out of this join altogether: not dialled, not
// recorded, not given to the address book. They are dialled only under a
// link decision (the transport's).
func (j *Joiner) JoinPreview(ctx context.Context, token string, links bool) (Preview, error) {
	tok, err := core.DecodeToken(token)
	if err != nil {
		return Preview{}, userErr("bad invite token: %v", err)
	}
	if !links {
		tok.Links = nil
	}
	if j.o.Name == "" || !core.ValidLabel(j.o.Name) {
		return Preview{}, userErr("this machine needs a valid name to join")
	}
	h := secretHash(tok.Secret)
	rec, err := j.r.m.st.GetJoin(ctx, h)
	switch {
	case err == nil && rec.State != store.JoinAccepted:
		return Preview{}, ErrInviteUsed
	case err != nil && !errors.Is(err, store.ErrNotFound):
		return Preview{}, err
	}
	recorded := err == nil
	var server string
	rp, a, err := j.call(joinCtx(ctx, tok), joinAddrs(tok), fingerprintCheck(tok, &server), JoinRequest{Op: JoinOpen, Invite: h, Proof: j.proof(tok)})
	if err != nil {
		return Preview{}, err
	}
	p, err := answerPreview(rp, a, server)
	if err != nil {
		return Preview{}, err
	}
	switch {
	case recorded && p.State == JoinStatePreviewed && !sameTerms(rec, p):
		return Preview{}, ErrTermsChanged
	case recorded && p.State != JoinStatePreviewed:
		p := recordPreview(rec)
		p.State = JoinStateAccepted
		return p, nil
	case p.State != JoinStatePreviewed:
		return Preview{}, ErrNoRecord
	}
	gen, err := j.r.checkPreview(ctx, p)
	if err != nil {
		return Preview{}, err
	}
	if recorded {
		gen, p = rec.Gen, recordPreview(rec)
	}
	j.mu.Lock()
	j.previews[h] = &previewed{tok: tok, preview: p, gen: gen}
	j.mu.Unlock()
	return p, nil
}

// joinAddrs are the addresses a join with tok dials: its pinned ones, then
// the link URLs a person approved (tok.Links is empty otherwise).
func joinAddrs(tok core.Token) []string { return slices.Concat(tok.Addrs, tok.Links) }

// joinCtx names the admin machine for a join over a link URL, whose hello
// must name its audience before its key is known.
func joinCtx(ctx context.Context, tok core.Token) context.Context {
	return WithJoinServer(ctx, hex.EncodeToString(tok.Fingerprint[:]))
}

type joinServerKey struct{}

// WithJoinServer names, for a join that may go over a link URL, the
// admin machine's node id (the token's fingerprint, which is the node
// id's bytes): JoinTransport does not carry it.
func WithJoinServer(ctx context.Context, server string) context.Context {
	return context.WithValue(ctx, joinServerKey{}, server)
}

// JoinServerOf is what WithJoinServer named, or "".
func JoinServerOf(ctx context.Context) string {
	s, _ := ctx.Value(joinServerKey{}).(string)
	return s
}

// sameLinks reports whether the record holds the link URLs of tok.
func sameLinks(rec store.Join, tok core.Token) bool {
	_, links := core.SplitAddrs(rec.Addrs)
	return slices.Equal(links, tok.Links)
}

func sameTerms(rec store.Join, p Preview) bool { return recordPreview(rec).ID == p.ID }

// recordPreview is the preview a recorded join was approved on.
func recordPreview(rec store.Join) Preview {
	p := Preview{State: JoinStatePreviewed, Room: rec.Room, Label: rec.Label, Create: rec.CreateID, Role: rec.Role,
		History: rec.History, Member: rec.Member, Admin: rec.Admin, Expires: rec.Expires}
	p.ID = previewID(p)
	p.AdminName = rec.AdminName
	return p
}

// answerPreview reads an open's answer.
func answerPreview(rp JoinReply, a JoinAnswer, server string) (Preview, error) {
	switch {
	case rp.Status == http.StatusTooManyRequests:
		return Preview{}, codedErr(ErrorRateLimited, "the admin machine is limiting invites; try again in %s", rp.RetryAfter.Round(time.Second))
	case rp.Status == http.StatusForbidden:
		return Preview{}, &JoinRefused{Code: a.Error}
	case rp.Status == http.StatusAccepted && a.State == JoinStateAccepted,
		rp.Status == http.StatusOK && a.State == JoinStateSigned:
		return Preview{State: a.State}, nil
	case rp.Status != http.StatusOK || a.State != JoinStatePreviewed || !validJoinRoom(a.Room):
		return Preview{}, errors.New("join: unexpected answer from the admin machine")
	}
	exp, err := time.Parse(timeLayout, a.Expires)
	if err != nil || a.Admin != server || a.Role != RoleMember && a.Role != RoleAdmin {
		return Preview{}, errors.New("join: the preview is malformed or names another admin")
	}
	p := Preview{State: JoinStatePreviewed, Room: a.Room.ID, Label: a.Room.Label, Create: a.Room.Create,
		Role: a.Role, History: a.History, Member: a.Member, Admin: a.Admin, Expires: exp}
	p.ID = previewID(p)
	if core.ValidLabel(a.AdminName) {
		p.AdminName = a.AdminName
	}
	return p, nil
}

// checkPreview refuses a preview a person here must not be asked to
// approve, and returns the room's generation here, read with the same
// view of the rooms (a pin or a leave holds r.mu while it writes). For a
// room held here, the admin machine must name the create entry and the
// label this machine holds: a different label is shown as a change, not
// as the room's name; a room held here whose label reads as local, which
// an older version could store, is not offered again under that name.
// For any other room, the label must pass remoteLabelProblem.
func (r *Rooms) checkPreview(ctx context.Context, p Preview) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rl := r.rooms[p.Room]
	switch {
	case rl == nil:
		if why := remoteLabelProblem(p.Label); why != "" {
			return 0, userErr("this invite's room cannot be joined here: %s", why)
		}
	case rl.createID != p.Create:
		return 0, userErr("this machine holds room %s with another create entry; the invite cannot be used here", p.Room)
	case rl.label != p.Label:
		return 0, userErr("the admin machine names room %s %s, but it is held here as %s; the label of a room cannot change, so the invite is refused",
			p.Room, Isolate(EscapeDisplay(p.Label)), Isolate(EscapeDisplay(r.ShownLabel(p.Room, rl.label))))
	case p.Room != localRoomID(r.m.ID) && reservedLocal(rl.label):
		return 0, userErr("room %s is held here with a label that reads as %s, the name of this machine's own room; "+
			"it still works here, but an invite cannot be used for it", p.Room, LocalLabel)
	}
	gen, _, err := r.m.st.RoomGen(ctx, p.Room)
	return gen, err
}

// unheld is wires without the entries room holds here already and those
// that do not parse, with the id of each: what a join must keep to give
// again. It also counts the entries of wires held here, and all those the
// room holds.
func (r *Rooms) unheld(room string, wires [][]byte) (out [][]byte, ids []string, held, holds int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rl := r.rooms[room]
	if rl != nil {
		holds = len(rl.state)
	}
	for _, w := range wires {
		e, err := core.ParseEntry(w)
		if err != nil {
			continue
		}
		if rl != nil {
			if _, kept := rl.state[e.ID()]; kept {
				held++
				continue
			}
		}
		out, ids = append(out, w), append(ids, e.ID())
	}
	return out, ids, held, holds
}

func validJoinRoom(r *JoinRoom) bool {
	return r != nil && core.ValidRoom(r.ID) && len(r.Create) == core.IDHexLen && isLowerHex(r.Create)
}
