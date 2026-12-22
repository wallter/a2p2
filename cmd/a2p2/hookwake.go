package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

const (
	exitWake    = 2 // with asyncRewake, starts a turn
	parentEvery = 5 * time.Second
)

// hookWake is the Stop hook that waits for mail (D195). It ends with exitWake
// and the fixed prompt on stderr, or quietly with 0 whatever happens.
func (c *cmd) hookWake(cl *localapi.Client, agent string) error {
	ctx, end := context.WithCancel(c.ctx)
	defer end()
	go whileParentLives(ctx, end, os.Getppid, parentEvery)
	if agent == "" || !c.waitToWake(ctx, cl, agent) {
		return nil
	}
	fmt.Fprintln(c.stderr(), harness.WakePrompt)
	return childExit(exitWake)
}

// waitToWake waits until the daemon has new mail for the agent and has taken
// the report. It rides out a daemon that is away, never starts one, and gives
// up when another wait is open or the daemon speaks another version.
func (c *cmd) waitToWake(ctx context.Context, cl rawClient, agent string) bool {
	q := localapi.InboxReq{Agent: agent, WaitMark: true, SignalOnly: true, Wake: true}
	down := outage{errOut: io.Discard, pace: c.pace}
	turn := c.pace.filled().turn
	for ctx.Err() == nil {
		_, res, err := inboxPage(ctx, cl, q, turn, time.Now().Add(turn+waitMargin))
		if err == nil && res.Unread > 0 {
			if ctx.Err() != nil {
				return false // not reported, so the next hook wakes
			}
			if err = commitMark(cl, agent, res.Mark); err == nil {
				return true
			}
		}
		if err == nil {
			down.settled()
			continue
		}
		// not_found: another wait reported the mail first.
		if code := localapi.RefusalOf(err).Code; code != node.ErrorUnavailable && code != node.ErrorNotFound || !down.pause(ctx, err) {
			return false
		}
	}
	return false
}

// whileParentLives ends the wait when the process that started the hook is
// gone, so that a crashed Claude Code leaves no waiting process behind.
func whileParentLives(ctx context.Context, end func(), parent func() int, every time.Duration) {
	first := parent()
	tick := time.NewTicker(every)
	defer tick.Stop()
	for parent() == first {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
	end()
}
