package daemon

// The client side: connecting to the daemon of a home, starting one in
// the background, and waiting for it to stop.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/store"
)

// daemonStart is how long a client waits for a daemon that starts to
// answer.
const daemonStart = 5 * time.Second

// ExitOldSchema and ExitNewSchema let the launching CLI explain a refused upgrade without
// opening the database or copying private log output into the terminal.
const (
	ExitOldSchema = 4
	ExitNewSchema = 5
)

// Connect returns a client for the daemon of home. If none runs it leaves
// the start to the service's daemon, if one waits (D100); else, or if that
// one does not answer in time, it starts the daemon in the background.
func Connect(ctx context.Context, home string) (*localapi.Client, error) {
	if err := PrepareHome(home); err != nil {
		return nil, err
	}
	c := Client(home)
	switch err := ping(ctx, c); {
	case err == nil:
		return c, nil
	case localapi.IsVersion(err):
		return nil, err // a daemon of another API runs: starting one cannot help
	}
	if serviceStands(home) {
		if err := answers(ctx, c, daemonStart, nil); err == nil {
			return c, nil
		} else if localapi.IsVersion(err) {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err // the caller gave up: nobody asks for a daemon now
	}
	refused, err := startDaemon(home)
	if err != nil {
		return nil, err
	}
	if err := answers(ctx, c, daemonStart, refused); err != nil {
		if errors.Is(err, store.ErrOldSchema) || errors.Is(err, store.ErrNewSchema) || localapi.IsVersion(err) {
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("the a2p2 daemon did not start; see %s", filepath.Join(home, "daemon.log"))
	}
	return c, nil
}

// answers waits up to d for the daemon of c to answer; a daemon of another
// API is an answer too (localapi.IsVersion). Only a child we launched
// can signal an unsupported schema. A service has no such channel.
func answers(ctx context.Context, c *localapi.Client, d time.Duration, refused <-chan error) error {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	for {
		err := ping(ctx, c)
		if err == nil || localapi.IsVersion(err) {
			return err
		}
		select {
		case reason := <-refused:
			return reason
		case <-ctx.Done():
			return err
		case <-time.After(50 * time.Millisecond):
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

func ping(ctx context.Context, c *localapi.Client) error {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	return c.Call(ctx, "status", localapi.StatusReq{Brief: true}, nil)
}

// Running reports whether a daemon is serving home, without starting one.
func Running(ctx context.Context, home string) (*localapi.Client, bool) {
	c := Client(home)
	return c, CheckHome(home) == nil && ping(ctx, c) == nil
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
