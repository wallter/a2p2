package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func (d *wakeDelivery) verified(ctx context.Context) error {
	if !d.watching {
		return d.guard.check(ctx)
	}
	for {
		err := d.guard.check(ctx)
		if err == nil {
			d.down.recovered()
			return nil
		}
		if errors.Is(err, errDaemonUpgraded) || ctx.Err() != nil || !d.down.pause(ctx, err) {
			return err
		}
	}
}

func (d *wakeDelivery) watchMail(ctx context.Context, once func() error) error {
	const normal, longest = 2 * time.Second, 8 * time.Second
	var pause time.Duration
	failures := 0
	for ctx.Err() == nil {
		d.overlap = false

		started := d.groupUntil
		if started.IsZero() {
			started = time.Now()
		}
		err := once()
		var delay time.Duration
		var away *outageError
		if errors.As(err, &away) {
			if !d.down.pause(ctx, away.err) {
				return nil
			}
			continue
		}
		switch exitCode(err) {
		case 0:
			failures = 0
			d.down.settled()

			if d.overlap && time.Since(started) < longest {
				pause = min(longest, max(normal, 2*pause))
			} else {
				pause = normal
			}
			d.groupUntil = time.Now().Add(pause)
			continue
		case exitWaitRanOut:
			d.down.settled()

			if d.groupUntil.IsZero() || time.Since(d.groupUntil) >= longest {
				d.groupUntil = time.Time{}
				pause = 0
			}
			failures = 0
			continue
		case 1:
			d.groupUntil = time.Time{}
			pause = 0
			if ctx.Err() != nil {
				return nil
			}
			failures++
			if failures == 5 {
				return fmt.Errorf("watch stopped after five consecutive failures: %w", err)
			}
			fmt.Fprintf(d.stderr(), "a2p2: %s. Retrying in five seconds.\n", errorText(err))
			delay = 5 * time.Second
		default:

			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
	}
	return nil
}

type wakeDelivery struct {
	path         string
	agent, batch string
	overlap      bool
	groupUntil   time.Time
	guard        versionGuard
	watching     bool
	down         outage
	errOut       io.Writer
}

func (d *wakeDelivery) stderr() io.Writer {
	if d.errOut != nil {
		return d.errOut
	}
	return os.Stderr
}

func (d *wakeDelivery) idleStart() time.Time {
	now := time.Now()
	if d.groupUntil.After(now) {
		return d.groupUntil
	}
	return now
}
func (d *wakeDelivery) accept(ctx context.Context, cl *localapi.Client, me string, res localapi.InboxResp) error {
	batch := res.Batch
	if !res.SignalOnly {
		batch = ""
	}
	replay := batch != "" && batch == d.batch && me == d.agent
	if !replay {
		if err := runWake(ctx, 30*time.Second, d.stderr(), d.path, harness.WakePrompt); err != nil {
			return err
		}
	}
	if err := commitMark(cl, me, res.Mark); err != nil {

		msg := "wake accepted by adapter but daemon did not confirm the report"
		if replay {
			msg = "duplicate wake skipped but daemon did not confirm the replacement report"
		}
		return &localapi.Error{Code: localapi.RefusalOf(err).Code, Cause: err,
			Msg: msg + ". Check a2p2 status and review the inbox before restarting the watcher"}
	}
	d.overlap = !replay && d.agent == me && res.SignalOnly && res.Overlap
	d.agent, d.batch = me, batch
	return nil
}

// runWake runs the program that starts a turn, and says if it is not certain that it did.
func runWake(parent context.Context, timeout time.Duration, errOut io.Writer, path string, args ...string) error {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Stderr = errOut
	if err := cmd.Run(); err != nil {

		timedOut := ctx.Err() == context.DeadlineExceeded
		if timedOut {
			err = context.DeadlineExceeded
		}
		state := cmd.ProcessState

		uncertain := cmd.Process != nil && (parent.Err() != nil || state == nil || !state.Exited() || state.ExitCode() == 2)
		if timedOut || uncertain {
			return &localapi.Error{Code: node.ErrorUnavailable, Cause: err,
				Msg: "wake adapter stopped (" + err.Error() + "). The prompt may already be queued. Check the session and inbox before restarting"}
		}
		return fmt.Errorf("wake adapter failed: %w", err)
	}
	return nil
}

type outageError struct{ err error }

func (e *outageError) Error() string { return e.err.Error() }

func (e *outageError) Unwrap() error { return e.err }

func (d *wakeDelivery) transient(c *cmd, err error) error {
	if d.watching && c.ctx.Err() == nil && localapi.RefusalOf(err).Code == node.ErrorUnavailable && !errors.Is(err, errDaemonUpgraded) {
		return &outageError{err}
	}
	return err
}
