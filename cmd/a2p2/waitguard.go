package main

import (
	"context"
	"errors"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

const exitDaemonUpgraded = 7

var errDaemonUpgraded = &localapi.Error{User: true, Code: node.ErrorVersion, Msg: "the daemon was upgraded; re-run with the new binary"}

// errDaemonGone ends a wait whose daemon went away and is not back in time.
// Its code is not unavailable, so that no loop retries it.
var errDaemonGone = &localapi.Error{User: true, Code: node.ErrorVersion, Msg: "the a2p2 daemon went away and is not back, so this wait ended; unless someone stopped it on purpose, run the same command again: it starts the daemon"}

// exitStatus is the status a2p2 leaves with: 1 for a refusal and 2 for wrong
// usage. a2p2 wait keeps exitCode's answer, where 2 also says to look before
// starting it again.
func exitStatus(err error) int {
	var wf waitFailed
	var le *localapi.Error
	switch {
	case errors.Is(err, errDaemonUpgraded) || errors.Is(err, errDaemonGone):
		return exitDaemonUpgraded
	case !errors.As(err, &wf) && errors.As(err, &le) && le.Code != "" && le.Code != node.ErrorInvalid:
		return 1
	}
	return exitCode(err)
}

// waitFailed marks what a2p2 wait ended with.
type waitFailed struct{ error }

func (w waitFailed) Unwrap() error { return w.error }

const versionProbeFor = 2 * time.Second

// versionGuard makes the calls of a wait. It ends the wait with
// errDaemonUpgraded when another build answers after an outage and, if gone is
// set, with errDaemonGone when no call succeeded for that long.
type versionGuard struct {
	cl    *localapi.Client
	base  string
	down  bool
	gone  time.Duration
	since time.Time // of the first failure after the last call that succeeded
}

func (g *versionGuard) CallRaw(ctx context.Context, name string, req, resp any) ([]byte, error) {
	if g.down {
		if err := g.check(ctx); err != nil {
			return nil, err
		}
	}
	raw, err := g.cl.CallRaw(ctx, name, req, resp)
	if err == nil {
		g.since = time.Time{}
	} else if unreachable(err) || localapi.RefusalOf(err).Code == node.ErrorUnavailable {
		g.down = true
		err = g.away(err)
	} else if localapi.IsVersion(err) && errors.Is(g.check(ctx), errDaemonUpgraded) {
		// Replaced between two calls, so that none of them failed.
		err = errDaemonUpgraded
	}
	return raw, err
}

// away notes that the daemon did not answer, and says when that ends the wait.
func (g *versionGuard) away(err error) error {
	if g.since.IsZero() {
		g.since = time.Now()
	}
	if g.gone > 0 && time.Since(g.since) >= g.gone {
		return errDaemonGone
	}
	return err
}

// ended is the error a wait ends with: one whose own time ran out while the
// daemon was away says the same as one that gave up on it.
func (g *versionGuard) ended(ctx context.Context, err error) error {
	if err != nil && g.gone > 0 && !g.since.IsZero() && ctx.Err() == nil && unreachable(err) && !errors.Is(err, errNoBaseline) {
		return errDaemonGone
	}
	return err
}

func (g *versionGuard) check(ctx context.Context) error {
	probe, cancel := context.WithTimeout(ctx, versionProbeFor)
	defer cancel()
	v, err := g.cl.DaemonVersion(probe)
	if err != nil {
		if g.base != "" {
			g.down = true
			return g.away(&localapi.Error{Msg: "could not verify the daemon's version: " + err.Error(), Code: node.ErrorUnavailable, Retryable: true, Cause: err})
		}
		return nil
	}
	g.down = false
	id := v.Version + "|" + v.APIPrefix
	switch {
	case g.base == "":
		g.base = id
	case id != g.base:
		return errDaemonUpgraded
	}
	return nil
}

// guardedRead reads the inbox once or, with a wait, until it ends, by the one
// rule for a daemon that goes away or is replaced meanwhile.
func (c *cmd) guardedRead(cl *localapi.Client, q localapi.InboxReq, wait time.Duration, features []string) ([]byte, localapi.InboxResp, error) {
	ride := waitRide{Features: features, pace: c.pace}
	if wait == 0 {
		return readInboxRide(c.ctx, cl, q, 0, ride)
	}
	guard := &versionGuard{cl: cl, gone: c.pace.filled().gone}
	if err := guard.check(c.ctx); err != nil {
		return nil, localapi.InboxResp{}, err
	}
	raw, res, err := readInboxRide(c.ctx, guard, q, wait, ride)
	return raw, res, guard.ended(c.ctx, err)
}
