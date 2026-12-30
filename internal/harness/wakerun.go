// The wake hook, a2p2 hook --event Wake: one wait for the mail of a session,
// and how a turn starts in each harness.

package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/mailwait"
	"github.com/wallter/a2p2/internal/node"
)

const (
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
func (r HookRun) hookWake(ctx context.Context, cl *localapi.Client, agent, session string, stdin *json.Decoder) error {
	name := r.Harness
	ctx, end := context.WithCancel(ctx)
	defer end()
	if agent == "" {
		return nil
	}
	// Until then a refused wait is tried again: the one before may be ending.
	var takeover time.Time
	var answers chan bool
	go whileParentLives(ctx, end, os.Getppid, parentEvery)
	if hasPlugin(name) {
		answers, takeover = make(chan bool), time.Now().Add(hookTakeover)
		go readAnswers(ctx, end, stdin, answers)
	}
	w := mailwait.Wait{Client: cl, Pace: r.Pace, Home: r.Home, Start: r.Start, Req: localapi.MailReq{Hook: true, Session: SessionOf(name, session, os.Getenv).ID, SettleMS: r.Pace.Filled().Settle.Milliseconds(),
		InboxReq: localapi.InboxReq{Agent: agent, Listen: &localapi.ListenReq{Kind: node.ListenHook, Since: time.Now()}}}}
	for failed := 0; ; {
		res, _, err := w.Next(ctx)
		if ctx.Err() != nil {
			return nil // not reported, so the next hook wakes
		}
		// The daemon was replaced during this wait: that wakes once. A hook that
		// is refused at once ends, or it would wake the session after every turn.
		replaced := localapi.IsVersion(err)
		if replaced && w.Calls == 1 {
			return nil
		}
		if err != nil && !replaced { // another wait is open
			if time.Now().After(takeover) {
				return nil
			}
			rest(ctx, time.Second)
			continue
		}
		if !r.wakeStillOn() {
			return nil
		}
		if name == "claude" { // the exit is the wake: nothing can answer it
			if _, err := fmt.Fprintln(r.Stderr, WakePrompt); err != nil {
				return err // leave the wake for the next hook
			}
			if !replaced {
				_ = w.Report(localapi.ReportedReq{Entries: res.Signal, Signal: true})
			}
			return ErrWake
		}
		err = r.startTurn(ctx, session, answers)
		if replaced {
			return err
		}
		if err == nil { // before the check of ctx: a plugin answers and then ends the wait
			failed = 0
			_ = w.Report(localapi.ReportedReq{Entries: res.Signal, Signal: true})
		}
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			if failed++; failed < wakeTries {
				rest(ctx, w.Pace.Filled().Retry<<(2*(failed-1)))
				continue
			}
			failed = 0
			reason := name + ": " + display.EscapeDisplay(err.Error())
			if err := w.Report(localapi.ReportedReq{Entries: res.Signal, Signal: true, Failed: reason}); err != nil {
				if !mailwait.Away(err) {
					return err
				}
				// The daemon may offer the same mail again after an outage.
				w.Pause(ctx)
			}
			continue // no turn started to replace this hook
		}
		if name == "codex" {
			return nil // the end of the next turn starts another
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

// wakeStillOn reads the setting again: the wait may have been long.
func (r HookRun) wakeStillOn() bool {
	cfg, err := daemon.LoadConfig(r.Home)
	return err == nil && cfg.Wake != daemon.WakeOff
}

// startTurn starts a turn with the fixed prompt, in the harness's own way, and
// returns nil once the harness took it.
func (r HookRun) startTurn(ctx context.Context, session string, answers <-chan bool) error {
	if r.Harness == "codex" {
		return runWake(ctx, queueFor, r.Stderr, "codex", "queue", "--thread="+session, "--message="+WakePrompt)
	}
	if _, err := fmt.Fprintln(r.Stdout, WakePrompt); err != nil {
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
