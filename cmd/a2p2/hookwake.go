package main

import (
	"context"
	"errors"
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

	replacedPrompt = "[a2p2] The a2p2 daemon was replaced by a version this wait cannot use. Check inbox once: waiting for mail starts again after this turn."
)

// hookWake is the Stop hook that waits for mail (D195). It ends with exitWake
// and a fixed prompt on stderr: for mail, or because the daemon was replaced
// during the wait by one that refuses it, since only a new turn starts a hook
// of the new version. In every other case it ends quietly with 0.
func (c *cmd) hookWake(cl *localapi.Client, agent string) error {
	ctx, end := context.WithCancel(c.ctx)
	defer end()
	go whileParentLives(ctx, end, os.Getppid, parentEvery)
	if agent == "" {
		return nil
	}
	guard := versionGuard{cl: cl}
	_ = guard.check(ctx)
	prompt := harness.WakePrompt
	if err := c.waitToWake(ctx, cl, agent); err != nil {
		// Only a change during this wait wakes: a session whose a2p2 never
		// matches the daemon would else be woken after every turn.
		if !localapi.IsVersion(err) || !errors.Is(guard.check(ctx), errDaemonUpgraded) {
			return nil
		}
		prompt = replacedPrompt
	}
	fmt.Fprintln(c.stderr(), prompt)
	return childExit(exitWake)
}

// waitToWake waits until the daemon has new mail for the agent and has taken
// the report. It rides out a daemon that is away for as long as the session
// lives, since ending would leave the session deaf, and never starts one. It
// keeps waiting at another version that knows the call, and gives up with the
// refusal when another wait is open or the daemon does not know it.
func (c *cmd) waitToWake(ctx context.Context, cl rawClient, agent string) error {
	q := localapi.InboxReq{Agent: agent, WaitMark: true, SignalOnly: true, Wake: true,
		Listen: &localapi.ListenReq{Kind: node.ListenHook, Since: time.Now(), Again: true}}
	down := outage{errOut: io.Discard, pace: c.pace}
	turn := c.pace.filled().turn
	for ctx.Err() == nil {
		_, res, err := inboxPage(ctx, cl, q, turn, time.Now().Add(turn+waitMargin))
		if err == nil && res.Unread > 0 {
			if ctx.Err() != nil {
				return ctx.Err() // not reported, so the next hook wakes
			}
			if err = commitReport(cl, localapi.MarkCommitReq{Agent: agent, Mark: res.Mark, Wake: true}); err == nil {
				return nil
			}
		}
		if err == nil {
			down.settled()
			continue
		}
		// not_found: another wait reported the mail first.
		if code := localapi.RefusalOf(err).Code; code != node.ErrorUnavailable && code != node.ErrorNotFound || !down.pause(ctx, err) {
			return err
		}
	}
	return ctx.Err()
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
