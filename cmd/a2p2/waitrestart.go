// A wait that outlives an upgrade starts itself again as the new version.

package main

import (
	"errors"
	"os"
	"strconv"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/mailwait"
	"github.com/wallter/a2p2/internal/node"
)

const (
	// envRestarts counts the restarts since a daemon last took the wait's calls.
	envRestarts = "A2P2_WAIT_RESTARTS"
	maxRestarts = 5

	exitDaemonUpgraded = 7
)

// mailwait.ErrDaemonGone ends a wait whose time ran out while the daemon was away.
var errDaemonGone = &localapi.Error{Code: node.ErrorUnavailable, Msg: "the time is up and the a2p2 daemon is away. If nobody stopped it on purpose, run the command again: it starts the daemon"}

type restartError struct{ error }

// exitStatus is the status a2p2 leaves with: 1 for a refusal and 2 for wrong
// usage. a2p2 wait keeps exitCode's answer, where 2 also says to look before
// starting it again.
func exitStatus(err error) int {
	var wf waitFailed
	var le *localapi.Error
	var stop signalStop
	switch {
	case errors.As(err, &stop):
		return stop.status
	case errors.Is(err, mailwait.ErrDaemonGone) || errors.As(err, new(restartError)):
		return exitDaemonUpgraded
	case !errors.As(err, &wf) && errors.As(err, &le) && le.Code != "" && le.Code != node.ErrorInvalid:
		return 1
	}
	return exitCode(err)
}

// waitFailed marks what a2p2 wait ended with.
type waitFailed struct{ error }

func (w waitFailed) Unwrap() error { return w.error }

func restarts() int {
	n, _ := strconv.Atoi(os.Getenv(envRestarts))
	return n
}

// orRestart starts the installed a2p2 again, with the time that is left, when
// a daemon of another version refused the wait. Else it returns err.
func (c *cmd) orRestart(w *mailwait.Wait, err error) error {
	if !localapi.IsVersion(err) {
		return err
	}
	n := restarts()
	if n >= maxRestarts {
		return restartError{err}
	}
	if n > 0 {
		w.Pause(c.ctx)
	}
	args := append([]string{}, os.Args...)
	if !w.Until.IsZero() {
		args = append(args, "--wait", strconv.Itoa(max(1, int(time.Until(w.Until).Seconds()))))
	}
	os.Setenv(envRestarts, strconv.Itoa(n+1))
	start := c.restart
	if start == nil {
		start = startAgain
	}
	err2 := start(startedAs(os.Args[0]), args)
	if err2 == nil || errors.As(err2, new(childExit)) {
		return err2
	}
	return restartError{errors.Join(err, err2)}
}
