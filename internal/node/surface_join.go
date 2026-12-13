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
// links: the person was shown the invite's link URLs and agreed to their
// use (Joiner.JoinPreview).
func (s *Surface) JoinPreview(ctx context.Context, token string, links bool) (Preview, error) {
	if s.j == nil {
		return Preview{}, userErr("joining is not available")
	}
	if err := s.dials(); err != nil {
		return Preview{}, err
	}
	if _, err := core.DecodeToken(token); err != nil {
		return Preview{}, userErr("not an invite: %v", err)
	}
	return s.j.JoinPreview(ctx, token, links)
}

// JoinAccept accepts the preview with id preview of the invite in token,
// approved at this machine (the CLI asks at a terminal; nothing proves who
// answered), and waits up to wait for the outcome; links as the preview
// was given them.
func (s *Surface) JoinAccept(ctx context.Context, token, preview string, wait time.Duration, links bool) (JoinOutcome, error) {
	if s.j == nil {
		return JoinOutcome{}, userErr("joining is not available")
	}
	if preview == "" {
		return JoinOutcome{}, userErr("name the preview approved (its id, from room/join)")
	}
	if err := s.dials(); err != nil {
		return JoinOutcome{}, err
	}
	o, err := s.j.JoinAccept(ctx, token, preview, min(wait, MaxWait), links)
	// The invite's addresses are dialled as given from the moment the
	// person accepted it, which recorded the join, so that the room is
	// pulled as soon as it is held; also when the outcome is not known yet.
	if serr := s.SeedBook(ctx); err == nil {
		err = serr
	}
	return o, err
}

// ResumeJoins follows every join still waiting for the admin machine's
// person (the daemon calls it at start and then every few seconds). With
// networking off it does nothing.
func (s *Surface) ResumeJoins(ctx context.Context, wait time.Duration) ([]JoinOutcome, error) {
	if s.j == nil || s.dials() != nil {
		return nil, nil
	}
	o, err := s.j.Resume(ctx, wait)
	if err == nil {
		err = s.SeedBook(ctx)
	}
	return o, err
}

// SeedBook learns the admin machines' addresses from the joins recorded
// here, through the book (which stores them when the daemon loaded it
// with LoadAddrBook): an admin the book dropped while the join waited, as
// not yet a member, is learned again once the join completes.
func (s *Surface) SeedBook(ctx context.Context) error {
	if s.book == nil {
		return nil
	}
	js, err := s.m.st.Joins(ctx, "")
	if err != nil {
		return err
	}
	for _, j := range js {
		if j.Admin != "" && len(j.Addrs) > 0 {
			s.book.Learn(j.Admin, j.Addrs, time.Time{})
		}
	}
	return nil
}
