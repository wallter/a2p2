package main

// a2p2 stop: tell the daemon to stop and wait for it to go.

import (
	"fmt"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
)

// stopDaemon tells the daemon to stop and returns once it has gone, so a
// script can remove the home right after.
func stopDaemon(c *cmd, cl *localapi.Client) error {
	// A daemon that has just taken the home's lock opens its socket a
	// moment later: while the lock is held, the stop is sent again until
	// it is heard, within stopWait.
	until := time.Now().Add(stopWait)
	for {
		err := cl.Call(c.ctx, "stop", nil, nil)
		if err == nil {
			break
		}
		if time.Now().After(until) || waitStopped(c.home, 0) || c.ctx.Err() != nil {
			return err
		}
		time.Sleep(stopRetry)
	}
	if !waitStopped(c.home, stopWait) {
		return fmt.Errorf("the daemon was told to stop and is still running after %s", stopWait)
	}
	return nil
}

// waitStopped and stopWait: `stop` returns once the daemon has exited, or
// fails after stopWait. Tests replace waitStopped.
var (
	waitStopped = daemon.WaitStopped
	stopWait    = 10 * time.Second
	stopRetry   = 100 * time.Millisecond
)
