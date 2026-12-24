package main

import (
	"context"
	"fmt"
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
	prompt := harness.WakePrompt
	w := mailWait{cl: cl, pace: c.pace, q: localapi.MailReq{Hook: true, SettleMS: settleDefault * 1000,
		InboxReq: localapi.InboxReq{Agent: agent, Listen: &localapi.ListenReq{Kind: node.ListenHook, Since: time.Now()}}}}
	res, _, err := w.next(ctx)
	switch {
	case ctx.Err() != nil:
		return nil // not reported, so the next hook wakes
	case localapi.IsVersion(err) && w.calls > 1:
		// The daemon was replaced during this wait: that wakes once. A hook that
		// is refused at once ends, or it would wake the session after every turn.
		prompt = replacedPrompt
	case err != nil: // another wait is open
		return nil
	default:
		_ = w.reported(res.Signal, true)
	}
	fmt.Fprintln(c.stderr(), prompt)
	return childExit(exitWake)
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
