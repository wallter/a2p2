package node

// JoinAccept: accepting the invite on the preview a person approved,
// and the join that follows.

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// JoinAccept accepts the invite in token on the preview preview (its ID),
// which JoinPreview showed to a person here who confirmed it; the local
// surface calls it only after that confirmation. It fails with
// ErrPreviewChanged unless that preview is the one stored here: the
// latest preview, or the one an earlier accept recorded, which nothing
// replaces. It first records the approved preview, then sends the accept
// carrying its identifier; the admin machine then raises a request for
// its person. An accept answered 429 or 503 is sent again after the
// answer's Retry-After, up to acceptTries in all. JoinAccept polls for up to wait (PROTOCOL 5.3) and
// returns how the join stands; a join still accepted keeps being followed
// by Resume. If the accept's answer is lost, calling JoinAccept again is
// safe.
func (j *Joiner) JoinAccept(ctx context.Context, token, preview string, wait time.Duration) (JoinOutcome, error) {
	return j.joinAccept(ctx, token, preview, wait, nil, nil)
}

// joinAccept is JoinAccept; with under, no person approved the preview: a
// setup permission must cover it, judged as the join is recorded (D98).
func (j *Joiner) joinAccept(ctx context.Context, token, preview string, wait time.Duration, under *store.Under, book *AddrBook) (JoinOutcome, error) {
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
		// Accepted before (its answer lost, or a restart since): the
		// record holds the terms approved.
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
	// The accept may have reached the admin even if its response was
	// lost. Use the recorded addresses on every return after acceptance.
	defer book.learnJoin(rec)
	check := func(server string) error {
		if server != rec.Admin {
			return ErrWrongKey
		}
		return nil
	}
	var rp JoinReply
	var a JoinAnswer
	for try := 1; ; try++ {
		rp, a, err = j.call(ctx, joinAddrs(tok), check, JoinRequest{Op: JoinAccept, Invite: h, Proof: j.proof(tok), Terms: p.ID})
		if err != nil {
			return JoinOutcome{}, err // the record stays; JoinAccept again, or Resume, finds out
		}
		if rp.Status != http.StatusTooManyRequests && rp.Status != http.StatusServiceUnavailable {
			break
		}
		// Limited or busy: the accept was not taken. Wait as the admin
		// machine says, and send it again.
		if try == acceptTries {
			return JoinOutcome{}, codedErr(ErrorRateLimited,
				"the admin machine is limiting joins; accept again in %s", max(rp.RetryAfter, time.Second).Round(time.Second))
		}
		if err := j.o.Sleep(ctx, min(max(rp.RetryAfter, time.Second), JoinRetryMax)); err != nil {
			return JoinOutcome{}, err
		}
	}
	switch {
	case rp.Status == http.StatusForbidden:
		j.forget(h)
		return j.end(ctx, rec, refusedOutcome(rec.Room, a.Error))
	case rp.Status == http.StatusAccepted, rp.Status == http.StatusOK && a.State == JoinStateSigned:
	default:
		return JoinOutcome{}, errors.New("join: unexpected answer from the admin machine")
	}
	j.forget(h) // the secret is not needed any more: polls name the invite by its hash
	return j.follow(ctx, rec, wait, book)
}

func (j *Joiner) forget(h string) {
	j.mu.Lock()
	delete(j.previews, h)
	j.mu.Unlock()
}
