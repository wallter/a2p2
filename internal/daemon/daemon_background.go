package daemon

import (
	"context"
	"log/slog"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

func resumeJoins(ctx context.Context, s *node.Surface) {
	for {
		if _, err := s.ResumeJoins(ctx, 0); err != nil && ctx.Err() == nil {
			slog.Warn("resuming joins", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(node.JoinRetry):
		}
	}
}

func settleAllowed(ctx context.Context, s *node.Surface, r *node.Rooms) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		if err := s.SettleAllowances(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("looking at the setup permissions", "err", err)
		}
		if err := s.Grants().Settle(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("looking at the permissions of other computers", "err", err)
		}
		if err := r.DecideAllowed(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("deciding the joins under setup permissions", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func prune(ctx context.Context, m *node.Machine, home string) {
	last := time.Now()
	dropOldUpgradeCopy(home, m.SteadyTime())
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}

		if err := m.Scrub(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("scrubbing", "err", err)
		}
		if m.PruneDue() || time.Since(last) >= time.Hour {
			last = time.Now()
			dropOldUpgradeCopy(home, m.SteadyTime())
			if err := m.Prune(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("pruning", "err", err)
			}
		}
	}
}
