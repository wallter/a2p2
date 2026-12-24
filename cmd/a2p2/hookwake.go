// The wake hook, a2p2 hook --event Wake: one wait for the mail of a session,
// and how a turn starts in each harness.

package main

import (
	"context"
	"fmt"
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
	if agent == "" {
		return nil
	}
	var takeover time.Time
	if name == "agy" { // on its own: no process above it to watch
		release, ok := agyWaits(ctx, end, c.home, call.Session, os.Getenv("ANTIGRAVITY_LS_ADDRESS"), parentEvery)
		if !ok {
			return nil
		}
		defer release()
		takeover = time.Now().Add(agyTakeover)
	} else {
		go whileParentLives(ctx, end, os.Getppid, parentEvery)
	}
	w := mailWait{cl: cl, pace: c.pace, home: c.home, q: localapi.MailReq{Hook: true, Session: harness.SessionOf(name, call.Session, getenv).ID, SettleMS: settleDefault * 1000,
		InboxReq: localapi.InboxReq{Agent: agent, Listen: &localapi.ListenReq{Kind: node.ListenHook, Since: time.Now()}}}}
	for {
		res, _, err := w.next(ctx)
		if ctx.Err() != nil {
			return nil // not reported, so the next hook wakes
		}
		// The daemon was replaced during this wait: that wakes once. A hook that
		// is refused at once ends, or it would wake the session after every turn.
		replaced := localapi.IsVersion(err) && w.calls > 1
		if err != nil && !replaced { // another wait is open
			if time.Now().After(takeover) {
				return nil
			}
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
			continue
		}
		if err == nil {
			_ = w.reported(res.Signal, true)
		}
		if stay, werr := c.startTurn(ctx, name, call); !stay || replaced || werr != nil {
			return werr
		}
	}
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
	case name == "agy":
		if !agyCurrent(c.home, call.Session) {
			return false, nil
		}
		err = runWake(ctx, queueFor, c.stderr(), "agy", "agentapi", "send-message", call.Session, harness.WakePrompt)
		return err == nil, err // after a failure it ends; the next turn starts another
	case name == "codex":
		return false, runWake(ctx, queueFor, c.stderr(), "codex", "queue", "--thread="+call.Session, "--message="+harness.WakePrompt)
	}
	_, err = fmt.Fprintln(c.stdout(), harness.WakePrompt)
	return err == nil, err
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
