// The wake hook, a2p2 hook --event Wake: one wait for the mail of a session,
// and how a turn starts in each harness.

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

const (
	exitWake    = 2 // with asyncRewake, starts a turn
	parentEvery = 5 * time.Second
	queueFor    = 30 * time.Second // of codex queue
)

// hookWake waits for the agent's mail and starts a turn for it (D195, D214). It
// also starts one when the daemon was replaced during the wait by one that
// refuses it, since only a turn starts a hook of the new version. It ends
// quietly in every other case: the session is gone, another wait is open, or the
// setting has changed.
func (c *cmd) hookWake(cl *localapi.Client, name, agent string, call harness.WakeCall) error {
	ctx, end := context.WithCancel(c.ctx)
	defer end()
	go whileParentLives(ctx, end, os.Getppid, parentEvery)
	guard := versionGuard{cl: cl}
	_ = guard.check(ctx)
	for agent != "" {
		// Only a change during this wait wakes: a session whose a2p2 never
		// matches the daemon would else be woken after every turn.
		err := c.waitToWake(ctx, cl, agent)
		if err != nil && (!localapi.IsVersion(err) || !errors.Is(guard.check(ctx), errDaemonUpgraded)) {
			return nil
		}
		if stay, werr := c.startTurn(ctx, name, call); !stay || werr != nil || err != nil {
			return werr
		}
	}
	return nil
}

// mayWake reads the setting again: the wait may have been long. In Claude Code
// the prompt hook does it (harness.refuseWake).
func (c *cmd) mayWake(name string, call harness.WakeCall) bool {
	cfg, err := daemon.LoadConfig(c.home)
	return err == nil && harness.Wakes(name, cfg.Wake, call.Mode)
}

// startTurn starts a turn with the fixed prompt, in the harness's own way. A
// plugin takes a line for each turn, so its hook stays.
func (c *cmd) startTurn(ctx context.Context, name string, call harness.WakeCall) (stay bool, err error) {
	switch {
	case name == "claude":
		fmt.Fprintln(c.stderr(), harness.WakePrompt)
		return false, childExit(exitWake)
	case !c.mayWake(name, call):
		return false, nil
	case name == "codex":
		return false, runWake(ctx, queueFor, c.stderr(), "codex", "queue", "--thread="+call.Session, "--message="+harness.WakePrompt)
	}
	_, err = fmt.Fprintln(c.stdout(), harness.WakePrompt)
	return err == nil, err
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
			if err = commitReport(cl, localapi.MarkCommitReq{Agent: agent, Mark: res.Mark}); err == nil {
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
