package daemon

// The client side: connecting to the daemon of a home, starting one in
// the background, and waiting for it to stop.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// A reachable socket can precede readiness by a database migration.
const (
	daemonStart = 5 * time.Second  // grace for a missing socket
	daemonReady = 30 * time.Second // ceiling even if the daemon keeps answering 503
)

// ExitOldSchema and ExitNewSchema let the launching CLI explain a refused upgrade without
// opening the database or copying private log output into the terminal.
const (
	ExitOldSchema = 4
	ExitNewSchema = 5
)

// Connect waits for a daemon already starting or for a waiting service
// (D100). Only fall back to launching a child if neither answers.
func Connect(ctx context.Context, home string) (*localapi.Client, error) {
	return ConnectWithStatus(ctx, home, nil)
}

// ConnectWithStatus optionally returns the successful readiness reply.
// A missing or unparseable snapshot is not a reason to start another daemon.
func ConnectWithStatus(ctx context.Context, home string, ready *localapi.BriefStatus) (*localapi.Client, error) {
	if ready != nil {
		*ready = localapi.BriefStatus{}
	}
	if err := PrepareHome(home); err != nil {
		return nil, err
	}
	c := Client(home)
	if err := ensureReady(ctx, home, func(ctx context.Context) error { return ping(ctx, c, ready) }); err != nil {
		// Cancellation can win just after a successful retry.
		if ready != nil {
			*ready = localapi.BriefStatus{}
		}
		return nil, err
	}
	return c, nil
}

// A service that disappears late in startup must not give a fallback
// child a second full startup window.
func ensureReady(parent context.Context, home string, probe func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(parent, daemonReady)
	defer cancel()
	err := probe(ctx)
	if err == nil || localapi.IsVersion(err) {
		return err
	}
	if transitioning(err) || serviceStands(home) {
		err = answers(ctx, probe, nil)
	} else {
		err = errNoAnswer
	}
	if errors.Is(err, errNoAnswer) && ctx.Err() == nil {
		refused, startErr := startDaemon(home)
		if startErr != nil {
			return startErr
		}
		err = answers(ctx, probe, refused)
	}
	switch {
	case parent.Err() != nil:
		return parent.Err()
	case errors.Is(err, context.DeadlineExceeded):
		return &localapi.Error{Code: node.ErrorUnavailable, Retryable: true, Msg: fmt.Sprintf("the a2p2 daemon did not become ready within %s. Check %s and try again", daemonReady, logPath(home))}
	case errors.Is(err, errNoAnswer):
		return fmt.Errorf("the a2p2 daemon did not start; see %s", logPath(home))
	}
	return err
}

// Only an actual daemon reply extends the wait. A transport error is
// retryable too, but says nothing about whether the socket is serving.
func transitioning(err error) bool {
	var reply *localapi.Error
	return errors.As(err, &reply) && reply.Code == node.ErrorUnavailable
}

var errNoAnswer = errors.New("no daemon answered during startup")

// answers preserves the caller's deadline and the child's schema refusal
// even during a slow start. Back off after the usual startup window.
func answers(ctx context.Context, probe func(context.Context) error, refused <-chan error) error {
	start := time.Now()
	for {
		err := probe(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil || localapi.IsVersion(err) {
			return err
		}
		delay := 50 * time.Millisecond
		if time.Since(start) >= daemonStart {
			if !transitioning(err) {
				select {
				case reason := <-refused:
					return reason
				default:
					return errNoAnswer
				}
			}
			delay = 250 * time.Millisecond
		}
		select {
		case reason := <-refused:
			return reason
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

// startDaemon starts the daemon of home in the background; tests replace it.
var startDaemon = func(home string) (<-chan error, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	// The daemon, under the home's lock, keeps the log's size (logfile.go).
	logf, err := os.OpenFile(logPath(home), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	defer logf.Close()
	cmd := daemonCmd(exe, home)
	cmd.Stdout, cmd.Stderr = logf, logf
	if cmd, err = startDetached(cmd); err != nil { // survive the caller's terminal
		return nil, fmt.Errorf("start daemon: %w", err)
	}
	// Another starter may win the lock. Keep waiting for its socket
	// after an ordinary child exit, even when our own daemon failed.
	refused := make(chan error, 1) // the caller may already have connected or timed out
	go func() {
		_ = cmd.Wait()
		switch cmd.ProcessState.ExitCode() {
		case ExitOldSchema:
			refused <- store.ErrOldSchema
		case ExitNewSchema:
			refused <- store.ErrNewSchema
		}
	}()
	return refused, nil
}

// daemonCmd is the command that starts the daemon of home. With an
// absolute home (the default, and the normal case) it runs in its home,
// not in the directory of whoever started it, so that it holds no
// directory someone may want to remove or unmount for as long as it runs.
// A relative home names a place from the caller's working directory, so
// the daemon keeps that directory, as it always has: no path is rewritten,
// since an absolute spelling could pass the socket path limit or, through
// a symlinked directory and "..", name another directory than the one the
// client resolves (D72). The environment is the caller's, with A2P2_HOME
// as given.
func daemonCmd(exe, home string) *exec.Cmd {
	cmd := exec.Command(exe, "daemon")
	if filepath.IsAbs(home) {
		cmd.Dir = home
	}
	cmd.Env = append(os.Environ(), "A2P2_HOME="+home)
	return cmd
}

// WaitStopped waits up to d for the daemon of home to have exited: its
// lock is free. It reports whether it did.
func WaitStopped(home string, d time.Duration) bool {
	f, err := os.OpenFile(filepath.Join(home, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return false
	}
	defer f.Close()
	for deadline := time.Now().Add(d); ; time.Sleep(50 * time.Millisecond) {
		if tryLock(f) == nil {
			unlock(f)
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
	}
}

// SockPath is the local API socket of home.
func SockPath(home string) string { return sockPath(home) }

func ping(ctx context.Context, c *localapi.Client, ready *localapi.BriefStatus) error {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	raw, err := c.CallRaw(ctx, "status", localapi.StatusReq{Brief: true}, nil)
	if err == nil && ready != nil {
		var st localapi.BriefStatus
		if json.Unmarshal(raw, &st) == nil {
			*ready = st
		}
	}
	return err
}

// Running reports whether a daemon is serving home, without starting one.
func Running(ctx context.Context, home string) (*localapi.Client, bool) {
	c := Client(home)
	return c, CheckHome(home) == nil && ping(ctx, c, nil) == nil
}

// startupScrub decides what the startup scrub's error means: a log still
// held by a reader (store.ErrScrubIncomplete) is logged and passed over,
// since the minute ticker tries again; any other error stops the start.
func startupScrub(err error) error {
	if errors.Is(err, store.ErrScrubIncomplete) {
		slog.Warn("scrubbing at startup", "err", err)
		return nil
	}
	return err
}
