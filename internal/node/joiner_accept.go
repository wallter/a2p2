package node

import (
	"context"
	"errors"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func (j *Joiner) JoinAccept(ctx context.Context, token, preview string, wait time.Duration) (JoinOutcome, error) {
	return j.joinAccept(ctx, token, preview, wait, nil, nil)
}

func (j *Joiner) joinAccept(ctx context.Context, token, preview string, wait time.Duration, under *store.Under, book *addrbook.Book) (JoinOutcome, error) {
	tok, err := core.DecodeToken(token)
	if err != nil {
		return JoinOutcome{}, userErr("bad invite token: %v", err)
	}
	h := secretHash(tok.Secret)
	release, _, err := j.hold(ctx, h, false)
	if err != nil {
		return JoinOutcome{}, err
	}
	defer release()
	j.mu.Lock()
	pv := j.previews[h]
	j.mu.Unlock()
	if pv == nil {

		rec, err := j.r.m.st.GetJoin(ctx, h)
		switch {
		case errors.Is(err, store.ErrNotFound):
			return JoinOutcome{}, ErrNoPreview
		case err != nil:
			return JoinOutcome{}, err
		case rec.State != store.JoinAccepted:
			return JoinOutcome{}, ErrInviteUsed
		}
		pv = &previewed{tok: tok, gen: rec.Gen, preview: recordPreview(rec)}
	}
	p := pv.preview
	if p.ID != preview {
		return JoinOutcome{}, ErrPreviewChanged
	}
	if gen, _, err := j.r.m.st.RoomGen(ctx, p.Room); err != nil {
		return JoinOutcome{}, err
	} else if gen != pv.gen {
		return JoinOutcome{}, ErrRoomChanged
	}
	now := j.r.m.now()
	jn := store.Join{Invite: h, Room: p.Room, Label: p.Label, CreateID: p.Create,
		Role: p.Role, History: p.History, Member: p.Member, Admin: p.Admin, AdminName: p.AdminName, Addrs: tok.Addrs, Gen: pv.gen,
		Expires: p.Expires, Created: now}
	var rec store.Join
	if under != nil {
		rec, _, err = j.r.m.st.AddAllowedJoin(ctx, jn, *under)
	} else {
		rec, _, err = j.r.m.st.AddJoin(ctx, jn)
	}
	switch {
	case err != nil:
		return JoinOutcome{}, err
	case rec.State != store.JoinAccepted:
		return JoinOutcome{}, ErrInviteUsed
	case !sameTerms(rec, p):
		return JoinOutcome{}, ErrTermsChanged
	}

	defer book.LearnJoin(rec)
	check := func(server string) error {
		if server != rec.Admin {
			return ErrWrongKey
		}
		return nil
	}
	var rp wire.JoinReply
	var a wire.JoinAnswer
	for try := 1; ; try++ {
		rp, a, err = j.call(ctx, joinAddrs(tok), check, wire.JoinRequest{Op: wire.JoinAccept, Invite: h, Proof: j.proof(tok), Terms: p.ID})
		if err != nil {
			return JoinOutcome{}, unreachableAdmin(tok, err)
		}
		if rp.Status != wire.JoinStatusTooManyRequests && rp.Status != wire.JoinStatusServiceUnavailable {
			break
		}

		if try == acceptTries {
			return JoinOutcome{}, codedErr(ErrorRateLimited,
				"the admin machine is limiting joins; accept again in %s", max(rp.RetryAfter, time.Second).Round(time.Second))
		}
		if err := j.o.Sleep(ctx, min(max(rp.RetryAfter, time.Second), JoinRetryMax)); err != nil {
			return JoinOutcome{}, err
		}
	}
	switch {
	case rp.Status == wire.JoinStatusForbidden:
		j.forget(h)
		return j.end(ctx, rec, refusedOutcome(rec.Room, a.Error))
	case rp.Status == wire.JoinStatusAccepted, rp.Status == wire.JoinStatusOK && a.State == wire.JoinStateSigned:
	default:
		return JoinOutcome{}, errors.New("join: unexpected answer from the admin machine")
	}
	j.forget(h)
	return j.follow(ctx, rec, wait, book)
}

func (j *Joiner) forget(h string) {
	j.mu.Lock()
	delete(j.previews, h)
	j.mu.Unlock()
}
