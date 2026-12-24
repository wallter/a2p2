// The wake hook, a2p2 hook --event Wake: one wait for the mail of a session,
// and how a turn starts in each harness.

package main

import (
	"context"
	"encoding/json"
	"errors"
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

	hookTakeover = 3 * parentEvery // how long a new hook lets the one before it end
	wakeTries    = 4               // with pauses of 2, 8 and 32 seconds
)

// hookWake waits for the agent's mail and starts a turn for it (D195, D214). It
// also starts one when the daemon was replaced during the wait by one that
// refuses it, since only a turn starts a hook of the new version. It ends
// quietly in every other case: the session is gone, another wait is open, or the
// setting has changed.
//
// Mail counts as signalled only once the harness took the wake. Until then the
// next look finds it again, here or in the next hook, unless the agent has read
// it. After wakeTries failures the daemon logs it and only newer mail wakes.
func (c *cmd) hookWake(cl *localapi.Client, name, agent string, call harness.WakeCall, stdin *json.Decoder) error {
	ctx, end := context.WithCancel(c.ctx)
	defer end()
	if agent == "" {
		return nil
	}
	// Until then a refused wait is tried again: the one before may be ending.
	var takeover time.Time
	var answers chan bool
	if name == "agy" { // on its own: no process above it to watch
		release, ok := agyWaits(ctx, end, c.home, call.Session, os.Getenv("ANTIGRAVITY_LS_ADDRESS"), parentEvery)
		if !ok {
			return nil
		}
		defer release()
		takeover = time.Now().Add(hookTakeover)
	} else {
		go whileParentLives(ctx, end, os.Getppid, parentEvery)
	}
	if harness.HasPlugin(name) {
		answers, takeover = make(chan bool), time.Now().Add(hookTakeover)
		go readAnswers(ctx, end, stdin, answers)
	}
	w := mailWait{cl: cl, pace: c.pace, home: c.home, q: localapi.MailReq{Hook: true, Session: harness.SessionOf(name, call.Session, getenv).ID, SettleMS: c.pace.filled().settle.Milliseconds(),
		InboxReq: localapi.InboxReq{Agent: agent, Listen: &localapi.ListenReq{Kind: node.ListenHook, Since: time.Now()}}}}
	for failed := 0; ; {
		res, _, err := w.next(ctx)
		if ctx.Err() != nil {
			return nil // not reported, so the next hook wakes
		}
		// The daemon was replaced during this wait: that wakes once. A hook that
		// is refused at once ends, or it would wake the session after every turn.
		replaced := localapi.IsVersion(err)
		if replaced && w.calls == 1 {
			return nil
		}
		if err != nil && !replaced { // another wait is open
			if time.Now().After(takeover) {
				return nil
			}
			rest(ctx, time.Second)
			continue
		}
		if name == "claude" { // the exit is the wake: nothing can answer it
			fmt.Fprintln(c.stderr(), harness.WakePrompt)
			if !replaced {
				_ = w.reported(res.Signal, true)
			}
			return childExit(exitWake)
		}
		if !c.mayWake(name, call) || name == "agy" && !agyCurrent(c.home, call.Session) {
			return nil
		}
		err = c.startTurn(ctx, name, call, answers)
		if replaced {
			return err
		}
		if err == nil { // before the check of ctx: a plugin answers and then ends the wait
			failed = 0
			_ = w.reported(res.Signal, true)
		}
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			if failed++; failed < wakeTries {
				rest(ctx, w.pace.filled().retry<<(2*(failed-1)))
				continue
			}
			failed = 0
			_ = w.report(localapi.ReportedReq{Entries: res.Signal, Signal: true, Failed: name + ": " + errorText(err)})
		}
		if name == "codex" || name == "agy" && err != nil {
			return err // the end of the next turn starts another
		}
	}
}

func rest(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// readAnswers takes a plugin's answers to the wakes. It closes the pipe to end
// the wait: when a turn starts, when the person stops one, and by its own end.
func readAnswers(ctx context.Context, end func(), stdin *json.Decoder, answers chan<- bool) {
	defer end()
	for {
		var took bool
		if stdin.Decode(&took) != nil {
			return
		}
		select {
		case answers <- took:
		case <-ctx.Done():
			return
		}
	}
}

// mayWake reads the setting again: the wait may have been long. In Claude Code
// the prompt hook does it (harness.refuseWake).
func (c *cmd) mayWake(name string, call harness.WakeCall) bool {
	cfg, err := daemon.LoadConfig(c.home)
	return err == nil && harness.Wakes(name, cfg.Wake, harness.ModeNow(name, call.Mode, harness.Options{}))
}

// startTurn starts a turn with the fixed prompt, in the harness's own way, and
// returns nil once the harness took it.
func (c *cmd) startTurn(ctx context.Context, name string, call harness.WakeCall, answers <-chan bool) error {
	switch name {
	case "agy":
		return runWake(ctx, queueFor, c.stderr(), "agy", "agentapi", "send-message", call.Session, harness.WakePrompt)
	case "codex":
		return runWake(ctx, queueFor, c.stderr(), "codex", "queue", "--thread="+call.Session, "--message="+harness.WakePrompt)
	}
	if _, err := fmt.Fprintln(c.stdout(), harness.WakePrompt); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case took := <-answers:
		if !took {
			return errors.New("the plugin could not give the session the wake")
		}
		return nil
	}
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
