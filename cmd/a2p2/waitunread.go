package main

import (
	"context"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
)

// unreadSet is every unread entry a wait selects, its version by its key.
type unreadSet map[string]string

// peekPage is one page of an unread listing, read with no trace.
func (c *cmd) peekPage(ctx context.Context, g *versionGuard, peek localapi.InboxReq, ride waitRide) (localapi.InboxResp, error) {
	if err := g.check(ctx); err != nil {
		return localapi.InboxResp{}, err
	}
	_, res, err := readInboxRide(ctx, g, peek, 0, ride)
	if err != nil {
		return res, c.rideError(err)
	}
	return res, nil
}

// unreadNow lists all unread mail, page by page: the oldest page alone would
// hide what arrived behind a long backlog.
func (c *cmd) unreadNow(ctx context.Context, o wakeOpts, g *versionGuard, peek localapi.InboxReq, ride waitRide, until time.Time) (unreadSet, error) {
	all := unreadSet{}
	for {
		res, err := retryLook(ctx, o, c.pace, until, func() (localapi.InboxResp, error) { return c.peekPage(ctx, g, peek, ride) })
		if err != nil {
			return nil, err
		}
		for _, e := range res.Entries {
			all[e.Key] = e.Version
		}
		if res.More == 0 || len(res.Entries) == 0 {
			return all, nil
		}
		peek.After = res.Entries[len(res.Entries)-1].ID
	}
}

// arrivedUnread reports whether mail of this wait is still unread: the message
// that woke it, or one that was not unread when it began, or was edited since.
// It ends at the wait's deadline, and answers no when that cuts it off.
func (c *cmd) arrivedUnread(o wakeOpts, g *versionGuard, peek localapi.InboxReq, ride waitRide, held unreadSet, woke string, deadline time.Time) (bool, error) {
	ctx, cancel := context.WithDeadline(c.ctx, deadline)
	defer cancel()
	now, err := c.unreadNow(ctx, o, g, peek, ride, deadline)
	if err != nil {
		if c.peekCutOff(ctx, err) {
			return false, nil
		}
		return false, err
	}
	for key, version := range now {
		if key == woke || held[key] != version {
			return true, nil
		}
	}
	return false, nil
}
