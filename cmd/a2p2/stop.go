package main

import (
	"fmt"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
)

func stopDaemon(c *cmd, cl *localapi.Client) error {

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

var (
	waitStopped = daemon.WaitStopped
	stopWait    = 10 * time.Second
	stopRetry   = 100 * time.Millisecond
)
