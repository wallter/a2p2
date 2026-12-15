package node

// Joining with an invite: its preview, the approval at this machine, and the joins still waiting for the admin's person.

import (
	"context"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// ---- joining ----

// JoinPreview opens the invite in token. Its dials to the token's
// addresses are the person's choice (they ran the join with that invite);
// nothing of them goes into the address book until the person accepts
// (JoinAccept), so a preview left there leaves nothing behind.
func (s *Surface) JoinPreview(ctx context.Context, token string) (Preview, error) {
	if s.j == nil {
		return Preview{}, userErr("joining is not available")
	}
	if err := s.dials(); err != nil {
		return Preview{}, err
	}
	if _, err := core.DecodeToken(token); err != nil {
		return Preview{}, userErr("not an invite: %v", err)
	}
	return s.j.JoinPreview(ctx, token)
}

// JoinAccept accepts the preview with id preview of the invite in token,
// approved at this machine (the CLI asks at a terminal; nothing proves who
// answered), and waits up to wait for the outcome.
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
	return s.j.joinAccept(ctx, token, preview, min(wait, MaxWait), nil, s.book)
}

// ResumeJoins follows every join still waiting for the admin machine's
// person (the daemon calls it at start and then every few seconds). With
// networking off it does nothing.
func (s *Surface) ResumeJoins(ctx context.Context, wait time.Duration) ([]JoinOutcome, error) {
	if s.j == nil || s.dials() != nil {
		return nil, nil
	}
	return s.j.resume(ctx, wait, s.book)
}

// SeedBook restores addresses from recorded joins at startup. During
// normal operation only the invite being accepted or signed is learned.
func (s *Surface) SeedBook(ctx context.Context) error {
	if s.book == nil {
		return nil
	}
	js, err := s.m.st.Joins(ctx, "")
	if err != nil {
		return err
	}
	for _, j := range js {
		s.book.learnJoin(j)
	}
	return nil
}
