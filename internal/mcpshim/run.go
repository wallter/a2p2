package mcpshim

import (
	"cmp"
	"context"
	"io"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wallter/a2p2/internal/localapi"
)

// Run serves the tools on stdio, going on from the program before if from is set.
func Run(ctx context.Context, c *localapi.Client, ready localapi.BriefStatus, harness, label, cwd, lead, version string, session localapi.Session, hookWakes func() (bool, string), d Daemon, from *Handover) error {
	sh := newShim(c, harness, label, cwd)
	sh.session, sh.hookWakes, sh.ensureDaemon, sh.patience = session, hookWakes, d.Ensure, daemonAway
	if from != nil {
		sh.goOnFrom(from)
	}
	s, err := sh.start(ctx, ready, lead, version)
	if err != nil {
		return err
	}
	if d.Replace == nil {
		return s.Run(ctx, &mcp.StdioTransport{})
	}
	pipe := newStdio(stdinReady, readStdin, d.Out, func(at agreed, rest []byte) error {
		return sh.handOver(ctx, s, d, at, rest)
	})
	sh.superseded = func(ctx context.Context, must bool) bool { return d.Successor(ctx) && pipe.closeFor(must) }
	if from == nil {
		return serve(ctx, s, pipe, nil)
	}
	pipe.session, pipe.rest = from.Session, from.Rest
	state, err := from.Session.state()
	if err != nil {
		return err
	}
	if from.Session.Initialized && from.Tools != toolsHash(ctx, s) {
		if _, err := io.WriteString(d.Out, toolsChanged); err != nil {
			return err
		}
	}
	return serve(ctx, s, pipe, state)
}

func serve(ctx context.Context, s *mcp.Server, pipe *stdio, state *mcp.ServerSessionState) error {
	ss, err := s.Connect(ctx, &mcp.IOTransport{Reader: pipe, Writer: pipe}, &mcp.ServerSessionOptions{State: state})
	if err != nil {
		return err
	}
	defer context.AfterFunc(ctx, func() { ss.Close() })()
	err = ss.Wait()
	return cmp.Or(ctx.Err(), err)
}
