package node

import (
	"context"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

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
