package node

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func (s *Surface) JoinPreview(ctx context.Context, token string) (Preview, error) {
	if s.j == nil {
		return Preview{}, userErr("joining is not available")
	}
	tok, err := core.DecodeToken(token)
	if err != nil {
		return Preview{}, userErr("not an invite: %v", err)
	}
	used := func() (bool, Preview, error) {
		rec, err := s.j.r.m.st.GetJoin(ctx, secretHash(tok.Secret))
		if errors.Is(err, store.ErrNotFound) || err == nil && rec.State == store.JoinAccepted {
			return false, Preview{}, nil
		}
		if err != nil {
			return true, Preview{}, err
		}
		p, err := s.j.r.usedHere(rec)
		return true, p, err
	}
	if yes, p, err := used(); yes {
		return p, err
	}
	if err := s.dials(); err != nil {
		return Preview{}, err
	}
	if err := s.j.r.m.hookAt("join:preview"); err != nil {
		return Preview{}, err
	}
	p, err := s.j.JoinPreview(ctx, token)
	if errors.Is(err, ErrInviteUsed) { // the daemon finished the join since the look above
		if yes, p, err := used(); yes {
			return p, err
		}
	}
	return p, err
}

// usedHere is the answer to an invite whose join ended here: State signed if
// this machine is a member by it, otherwise why it is not.
func (r *Rooms) usedHere(rec store.Join) (Preview, error) {
	r.mu.Lock()
	rl := r.rooms[rec.Room]
	member := rl != nil && slices.Contains(rl.st.Members, r.m.ID)
	r.mu.Unlock()
	switch {
	case rec.State == store.JoinSigned && member:
		p := recordPreview(rec)
		p.State = wire.JoinStateSigned
		return p, nil
	case joinFailed(rec):
		return Preview{}, codedErr(ErrorAlreadyDone, "this invite was used on this machine already: %s", JoinRefusedText(rec.Reason))
	}
	return Preview{}, ErrInviteUsed
}

func joinFailed(j store.Join) bool {
	return j.State == store.JoinRefused || j.State == store.JoinExpired || j.State == store.JoinRemoved
}

func (s *Surface) JoinAccept(ctx context.Context, token, preview string, wait time.Duration) (JoinOutcome, error) {
	if s.j == nil {
		return JoinOutcome{}, userErr("joining is not available")
	}
	if preview == "" {
		return JoinOutcome{}, userErr("name the preview approved (its id, from room/join)")
	}
	if err := s.dials(); err != nil {
		return JoinOutcome{}, err
	}
	o, err := s.j.joinAccept(ctx, token, preview, min(wait, MaxWait), nil, s.book)
	if tok, bad := core.DecodeToken(token); err == nil && bad == nil && s.onReached != nil {
		// It answered: pull now, not after the pause that its old address earned.
		s.onReached(hex.EncodeToString(tok.Fingerprint[:]))
	}
	return o, err
}

func (s *Surface) ResumeJoins(ctx context.Context, wait time.Duration) ([]JoinOutcome, error) {
	if s.j == nil || s.dials() != nil {
		return nil, nil
	}
	return s.j.resume(ctx, wait, s.book)
}

func (s *Surface) SeedBook(ctx context.Context) error {
	if s.book == nil {
		return nil
	}
	js, err := s.m.st.Joins(ctx, "")
	if err != nil {
		return err
	}
	for _, j := range js {
		s.book.LearnJoin(j)
	}
	return nil
}

// joinFailedShown is how long after its accept a failed join is in the status.
const joinFailedShown = 7 * 24 * time.Hour

// joining is the oldest unanswered join of each room this machine is not a
// member of, with a Reason if its admin does not know of it, and for a room without one its newest join, if that failed.
// An older invite can still wait for a room this machine is in: cancelling that
// join would leave the room, so it is not shown.
func (s *Surface) joining(ctx context.Context, rooms []RoomInfo) ([]store.Join, error) {
	js, err := s.m.st.Joins(ctx, "")
	seen := map[string]bool{}
	for _, r := range rooms {
		seen[r.ID] = slices.ContainsFunc(r.Members, func(m MemberInfo) bool { return m.Node == s.m.ID })
	}
	var out []store.Join
	for _, j := range js {
		if j.State == store.JoinAccepted && !seen[j.Room] {
			seen[j.Room] = true
			if s.j != nil && s.j.waitsUnsent(j.Invite) {
				j.Reason = ReasonNotAccepted
			}
			out = append(out, j)
		}
	}
	for _, j := range slices.Backward(js) {
		if !seen[j.Room] && joinFailed(j) && s.m.now().Sub(j.Created) < joinFailedShown {
			out = append(out, j)
		}
		seen[j.Room] = true
	}
	return out, err
}
