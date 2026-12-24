package daemon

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

const (
	daemonStart = 5 * time.Second
	daemonReady = 30 * time.Second
)

const (
	ExitOldSchema     = 4
	ExitNewSchema     = 5
	ExitNoUpgradeCopy = 6
)

func Connect(ctx context.Context, home string) (*localapi.Client, error) {
	return ConnectWithStatus(ctx, home, nil)
}

func ConnectWithStatus(ctx context.Context, home string, ready *localapi.BriefStatus) (*localapi.Client, error) {
	if ready != nil {
		*ready = localapi.BriefStatus{}
	}
	if err := PrepareHome(home); err != nil {
		return nil, err
	}
	if _, err := LoadConfig(home); err != nil {
		return nil, err
	}
	c := Client(home)
	if err := ensureReady(ctx, home, func(ctx context.Context) error { return ping(ctx, c, ready) }); err != nil {

		if ready != nil {
			*ready = localapi.BriefStatus{}
		}
		return nil, err
	}
	return c, nil
}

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

func transitioning(err error) bool {
	var reply *localapi.Error
	return errors.As(err, &reply) && reply.Code == node.ErrorUnavailable
}

var errNoAnswer = errors.New("no daemon answered during startup")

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

var startDaemon = func(home string) (<-chan error, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}

	logf, err := os.OpenFile(logPath(home), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	defer logf.Close()
	cmd := daemonCmd(exe, home)
	cmd.Stdout, cmd.Stderr = logf, logf
	if cmd, err = startDetached(cmd); err != nil {
		return nil, fmt.Errorf("start daemon: %w", err)
	}

	refused := make(chan error, 1)
	go func() {
		_ = cmd.Wait()
		switch cmd.ProcessState.ExitCode() {
		case ExitOldSchema:
			refused <- store.ErrOldSchema
		case ExitNewSchema:
			refused <- store.ErrNewSchema
		case ExitNoUpgradeCopy:
			refused <- store.ErrNoUpgradeCopy
		}
	}()
	return refused, nil
}

func daemonCmd(exe, home string) *exec.Cmd {
	cmd := exec.Command(exe, "daemon")
	if filepath.IsAbs(home) {
		cmd.Dir = home
	}
	cmd.Env = append(os.Environ(), "A2P2_HOME="+home)
	return cmd
}

// Crashed says whether the last daemon left its socket behind. It does not say
// whether another one runs: ask only when nobody answered.
func Crashed(home string) bool {
	_, err := os.Lstat(sockPath(home))
	return err == nil
}

// ForgetCrash makes a home whose daemon crashed one whose daemon was stopped, so
// that no wait starts it again. It reports whether no daemon runs.
func ForgetCrash(home string) bool {
	f, err := openLock(home)
	if err != nil {
		return false
	}
	defer releaseLock(f)
	_ = os.Remove(sockPath(home))
	return true
}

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

func Running(ctx context.Context, home string) (*localapi.Client, bool) {
	c := Client(home)
	return c, CheckHome(home) == nil && ping(ctx, c, nil) == nil
}

func startupScrub(err error) error {
	if errors.Is(err, store.ErrScrubIncomplete) {
		slog.Warn("scrubbing at startup", "err", err)
		return nil
	}
	return err
}
