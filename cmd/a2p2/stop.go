package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
)

// daemonThere says whether a daemon has the home, also one that does not answer
// or is of another version. ended looks, when nobody answers, whether none runs.
func daemonThere(c *cmd, ended func(home string) bool) (cl *localapi.Client, runs bool) {
	cl, ok := daemon.Running(c.ctx, c.home)
	if ok {
		return cl, true
	}
	_, err := os.Stat(c.home)
	return cl, err == nil && !ended(c.home)
}

func stopDaemon(c *cmd, cl *localapi.Client) error {

	until := time.Now().Add(stopWait)
	for {
		callUntil := time.Now().Add(stopCallTimeout)
		if until.Before(callUntil) {
			callUntil = until
		}
		callCtx, cancel := context.WithDeadline(c.ctx, callUntil)
		err := cl.Call(callCtx, "stop", nil, nil)
		cancel()
		if err == nil {
			break
		}
		if time.Now().After(until) || waitStopped(c.home, 0) || c.ctx.Err() != nil {
			return err
		}
		if !sleepCtx(c.ctx, stopRetry) {
			return c.ctx.Err()
		}
	}
	waitUntil := time.Now().Add(stopWait)
	for {
		if waitStopped(c.home, 0) {
			return nil
		}
		if c.ctx.Err() != nil {
			return c.ctx.Err()
		}
		if time.Now().After(waitUntil) {
			return fmt.Errorf("the daemon was told to stop and is still running after %s", stopWait)
		}
		if !sleepCtx(c.ctx, stopRetry) {
			return c.ctx.Err()
		}
	}
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

var (
	waitStopped     = daemon.WaitStopped
	stopWait        = 10 * time.Second
	stopCallTimeout = 2 * time.Second
	stopRetry       = 100 * time.Millisecond
)
