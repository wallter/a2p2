package node

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/wire"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func (j *Joiner) JoinPreview(ctx context.Context, token string) (Preview, error) {
	tok, err := core.DecodeToken(token)
	if err != nil {
		return Preview{}, userErr("bad invite token: %v", err)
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
	rp, a, err := j.call(ctx, joinAddrs(tok), fingerprintCheck(tok, &server), wire.JoinRequest{Op: wire.JoinOpen, Invite: h, Proof: j.proof(tok)})
	if err != nil {
		return Preview{}, unreachableAdmin(tok, err)
	}
	p, err := answerPreview(rp, a, server)
	if err != nil {
		return Preview{}, err
	}
	switch {
	case recorded && p.State == wire.JoinStatePreviewed && !sameTerms(rec, p):
		return Preview{}, ErrTermsChanged
	case recorded && p.State != wire.JoinStatePreviewed:
		p := recordPreview(rec)
		p.State = wire.JoinStateAccepted
		return p, nil
	case p.State != wire.JoinStatePreviewed:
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

func joinAddrs(tok core.Token) []string { return tok.Addrs }

// unreachableAdmin names the address and the next step when no connection to
// the invite's machine was made. Nothing reached it, so the invite is unused.
func unreachableAdmin(tok core.Token, err error) error {
	var op *net.OpError
	why := ""
	switch {
	case errors.As(err, &op) && op.Op == "dial":
		why = op.Err.Error()
	case errors.Is(err, context.DeadlineExceeded):
		why = "no answer in time"
	default:
		return err
	}
	return codedErr(ErrorUnavailable, "cannot reach the admin machine of this invite (%s: %s). Check that a2p2 runs there "+
		"with networking on and that nothing blocks that TCP port from here, then run: a2p2 net check --invite. The invite still works", strings.Join(tok.Addrs, ", "), why)
}

func sameTerms(rec store.Join, p Preview) bool { return recordPreview(rec).ID == p.ID }

func recordPreview(rec store.Join) Preview {
	p := Preview{State: wire.JoinStatePreviewed, Room: rec.Room, Label: rec.Label, Create: rec.CreateID, Role: rec.Role,
		History: rec.History, Member: rec.Member, Admin: rec.Admin, Expires: rec.Expires}
	p.ID = previewID(p)
	p.AdminName = rec.AdminName
	return p
}

func answerPreview(rp wire.JoinReply, a wire.JoinAnswer, server string) (Preview, error) {
	switch {
	case rp.Status == wire.JoinStatusTooManyRequests:
		return Preview{}, codedErr(ErrorRateLimited, "the admin machine is limiting invites; try again in %s", rp.RetryAfter.Round(time.Second))
	case rp.Status == wire.JoinStatusForbidden:
		return Preview{}, &JoinRefused{Code: a.Error}
	case rp.Status == wire.JoinStatusAccepted && a.State == wire.JoinStateAccepted,
		rp.Status == wire.JoinStatusOK && a.State == wire.JoinStateSigned:
		return Preview{State: a.State}, nil
	case rp.Status != wire.JoinStatusOK || a.State != wire.JoinStatePreviewed || !validJoinRoom(a.Room):
		return Preview{}, errors.New("join: unexpected answer from the admin machine")
	}
	exp, err := time.Parse(timeFormat, a.Expires)
	if err != nil || a.Admin != server || a.Role != RoleMember && a.Role != RoleAdmin {
		return Preview{}, errors.New("join: the preview is malformed or names another admin")
	}
	p := Preview{State: wire.JoinStatePreviewed, Room: a.Room.ID, Label: a.Room.Label, Create: a.Room.Create,
		Role: a.Role, History: a.History, Member: a.Member, Admin: a.Admin, Expires: exp}
	p.ID = previewID(p)
	if core.ValidLabel(a.AdminName) {
		p.AdminName = a.AdminName
	}
	return p, nil
}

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
			p.Room, display.Isolate(display.EscapeDisplay(p.Label)), display.Isolate(display.EscapeDisplay(r.ShownLabel(p.Room, rl.label))))
	case p.Room != localRoomID(r.m.ID) && reservedLocal(rl.label):
		return 0, userErr("room %s is held here with a label that reads as %s, the name of this machine's own room; "+
			"it still works here, but an invite cannot be used for it", p.Room, LocalLabel)
	}
	gen, _, err := r.m.st.RoomGen(ctx, p.Room)
	return gen, err
}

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

func validJoinRoom(r *wire.JoinRoom) bool {
	return r != nil && core.ValidRoom(r.ID) && len(r.Create) == core.IDHexLen && core.IsLowerHex(r.Create)
}

func previewID(p Preview) string {
	h := sha512.New384()
	for _, l := range []string{"a2p2 join preview 3", p.Room, p.Label, p.Create, p.Role,
		strconv.FormatBool(p.History), strconv.FormatBool(p.Member), p.Admin, joinTime(p.Expires)} {
		h.Write([]byte(l + "\n"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func joinTime(t time.Time) string { return t.UTC().Format(timeFormat) }
