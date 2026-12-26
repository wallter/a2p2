// Ctrl-C and TERM. main ends the context of the command with either, and a
// read of standard input looks at no context: every one goes through
// interruptible, so that the command ends at once.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
)

// signalled is why a signal ended the context.
type signalled struct{ sig os.Signal }

func (s signalled) Error() string { return s.sig.String() + " signal" }

func signalContext(parent context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(parent)
	got := make(chan os.Signal, 1)
	signal.Notify(got, os.Interrupt, syscall.SIGTERM)
	go func() {
		select {
		case s := <-got:
			cancel(signalled{s})
		case <-ctx.Done():
		}
	}()
	return ctx, func() { cancel(nil); signal.Stop(got) }
}

// signalStop ends a command that a signal stopped, with the exit status a shell
// gives such a command. changed says what did not happen.
type signalStop struct {
	status  int
	changed string
}

func (s signalStop) Error() string { return "stopped; " + s.changed }

// interrupted says whether a signal ended the context of the command.
func (c *cmd) interrupted() bool { return errors.As(context.Cause(c.ctx), new(signalled)) }

// brokenOff says whether err is only what the end of the context did to a call.
// a2p2 wait has statuses of its own.
func brokenOff(err error) bool {
	return (errors.Is(err, context.Canceled) || errors.As(err, new(signalled))) && !errors.As(err, new(waitFailed))
}

const nothingChanged = "nothing changed"

func (c *cmd) stopFor(changed string) error {
	var s signalled
	if errors.As(context.Cause(c.ctx), &s) && s.sig == syscall.SIGTERM {
		return signalStop{128 + int(syscall.SIGTERM), changed}
	}
	return signalStop{128 + int(syscall.SIGINT), changed}
}

// interruptible runs a read of standard input and gives up on it when the
// command is stopped. The read goes on behind; the process ends next.
func interruptible[T any](c *cmd, changed string, read func() (T, error)) (T, error) {
	var none T
	if c.ctx.Err() != nil {
		return none, c.stopFor(changed)
	}
	type result struct {
		value T
		err   error
	}
	done := make(chan result, 1)
	go func() {
		v, err := read()
		done <- result{v, err}
	}()
	select {
	case r := <-done:
		return r.value, r.err
	case <-c.ctx.Done():
		if c.isTerminal() {
			fmt.Fprintln(c.stderr()) // the cursor stands behind the question or ^C
		}
		return none, c.stopFor(changed)
	}
}
