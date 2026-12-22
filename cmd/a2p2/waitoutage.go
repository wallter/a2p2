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
	pace    waitPace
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
	case <-time.After(o.pace.outageDelay(o.retries)):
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

func (p waitPace) outageDelay(retries int) time.Duration {
	p = p.filled()
	d := p.retry
	for range retries {
		if d >= p.retryCap {
			break
		}
		d *= 2
	}
	return min(d, p.retryCap)
}
