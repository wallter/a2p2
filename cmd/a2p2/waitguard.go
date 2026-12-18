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

func exitStatus(err error) int {
	if errors.Is(err, errDaemonUpgraded) {
		return exitDaemonUpgraded
	}
	return exitCode(err)
}

const versionProbeFor = 2 * time.Second

type versionGuard struct {
	cl   *localapi.Client
	base string
	down bool
}

func (g *versionGuard) CallRaw(ctx context.Context, name string, req, resp any) ([]byte, error) {
	if g.down {
		if err := g.check(ctx); err != nil {
			return nil, err
		}
	}
	raw, err := g.cl.CallRaw(ctx, name, req, resp)
	if err != nil && (unreachable(err) || localapi.RefusalOf(err).Code == node.ErrorUnavailable) {
		g.down = true
	}
	return raw, err
}

func (g *versionGuard) check(ctx context.Context) error {
	probe, cancel := context.WithTimeout(ctx, versionProbeFor)
	defer cancel()
	v, err := g.cl.DaemonVersion(probe)
	if err != nil {
		if g.base != "" {
			g.down = true
			return &localapi.Error{Msg: "could not verify the daemon's version: " + err.Error(), Code: node.ErrorUnavailable, Retryable: true, Cause: err}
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
