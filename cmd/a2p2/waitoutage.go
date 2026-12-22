package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"
)

type outage struct {
	down    bool
	retries int
	errOut  io.Writer
}

func (o *outage) stderr() io.Writer {
	if o.errOut != nil {
		return o.errOut
	}
	return os.Stderr
}

func (o *outage) pause(ctx context.Context, cause error) bool {
	if !o.down {
		o.down = true
		fmt.Fprintf(o.stderr(), "a2p2: the daemon is not answering (%s); retrying until it is back\n", errorText(cause))
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(outageDelay(o.retries)):
		o.retries++
		return true
	}
}

func (o *outage) recovered() {
	if o.down {
		fmt.Fprintln(o.stderr(), "a2p2: the daemon is back")
	}
	o.down = false
}

func (o *outage) settled() { o.down, o.retries = false, 0 }

func outageDelay(retries int) time.Duration {
	d := waitRetry
	for range retries {
		if d >= waitRetryCap {
			break
		}
		d *= 2
	}
	return min(d, waitRetryCap)
}
