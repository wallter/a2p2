package daemon

// What a run keeps doing in the background: joins waiting for a person,
// setup permissions settling, and the hourly pruning.

import (
	"context"
	"log/slog"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

// resumeJoins follows joins waiting for the admin machine's person: at
// start, then every node.JoinRetry, one poll each.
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

// settleAllowed ends the setup permissions whose time is over, and decides
// again the joins that wait under one (D98): at start, since a restart may
// have come between an accept and its approval, and then every minute.
func settleAllowed(ctx context.Context, s *node.Surface, r *node.Rooms) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		if err := s.SettleAllowances(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("looking at the setup permissions", "err", err)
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

// prune runs the pruning pass hourly, and within a minute of a read
// asking for it.
func prune(ctx context.Context, m *node.Machine) {
	last := time.Now()
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		// Withdrawn and expired text leaves the store's files within a
		// minute (requirement D9), not only its tables.
		if err := m.Scrub(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("scrubbing", "err", err)
		}
		if m.PruneDue() || time.Since(last) >= time.Hour {
			last = time.Now()
			if err := m.Prune(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("pruning", "err", err)
			}
		}
	}
}
