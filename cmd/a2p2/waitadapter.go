// The adapter side of a2p2 wait --watch --notify-to.

package main

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/mailwait"
	"github.com/wallter/a2p2/internal/node"
)

const (
	adapterFor      = 30 * time.Second
	adapterRetry    = 5 * time.Second
	adapterFailures = 5 // in a row, then the watch stops
)

// watchMail gives the adapter a signal for each batch of new mail, until it is
// stopped. It remembers what it signalled, so that a daemon that has restarted
// and forgot makes no second signal.
func (c *cmd) watchMail(w *mailwait.Wait, path string) error {
	ctx, stop := signal.NotifyContext(c.ctx, syscall.SIGHUP)
	defer stop()
	told := map[localapi.SeenEntry]bool{}
	for failures := 0; ; {
		res, _, err := w.Next(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return err
		}
		news := false
		for _, e := range res.Signal {
			news = news || !told[e]
		}
		if news {
			err := runWake(ctx, adapterFor, c.stderr(), path, harness.WakePrompt)
			if err != nil {
				if failures++; exitCode(err) != 1 {
					return err
				} else if failures == adapterFailures {
					return fmt.Errorf("watch stopped after %d failures in a row: %w", failures, err)
				}
				fmt.Fprintf(c.stderr(), "a2p2: %s. Retrying in five seconds.\n", errorText(err))
				select {
				case <-ctx.Done():
					return nil
				case <-time.After(adapterRetry):
				}
				continue
			}
		}
		failures = 0
		if len(told) > node.MaxSignalled {
			clear(told)
		}
		for _, e := range res.Signal {
			told[e] = true
		}
		if err := w.Report(localapi.ReportedReq{Entries: res.Signal, Signal: true}); err != nil {
			w.Pause(ctx)
		}
	}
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
