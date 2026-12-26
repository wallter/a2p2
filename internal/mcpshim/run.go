package mcpshim

import (
	"cmp"
	"context"
	"io"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
)

// Opts says for whom the server speaks, and as which program.
type Opts struct {
	Program
	Harness, Label, Cwd string
	Lead                string // of a worker: the only agent it can write to; empty for any other
	Session             localapi.Session
	Out                 io.Writer // stdout, to the harness
	// HookWakes says whether the harness's hook wakes this session on mail, and
	// what to tell the agent if not. It is asked again for each answer.
	HookWakes func() (on bool, note string)
}

// Run serves the tools on stdio until ctx or stdin ends. It starts the daemon if
// none runs, now and at any later tool call, and goes on with the session that an
// a2p2 before this one handed over.
func Run(ctx context.Context, o Opts) error {
	from, err := resume()
	if err != nil {
		return err
	}
	var ready localapi.BriefStatus
	c, err := daemon.ConnectWithStatus(ctx, o.Home, &ready)
	if localapi.IsVersion(err) || err != nil && from != nil && ctx.Err() == nil { // a running session does not end for it
		c, err = daemon.Client(o.Home), nil
	}
	if err != nil {
		return err
	}
	return run(ctx, c, ready, o, from)
}

func run(ctx context.Context, c *localapi.Client, ready localapi.BriefStatus, o Opts, from *handover) error {
	d := newDaemonStarter(ctx, c, o.Program)
	sh := newShim(c, o.Harness, o.Label, o.Cwd)
	sh.session, sh.hookWakes, sh.ensureDaemon, sh.patience = o.Session, o.HookWakes, d.ensure, daemonAway
	if from != nil {
		sh.goOnFrom(from)
	}
	s, err := sh.start(ctx, ready, o.Lead, o.Version)
	if err != nil {
		return err
	}
	if d.Replace == nil {
		return s.Run(ctx, &mcp.StdioTransport{})
	}
	pipe := newStdio(stdinReady, readStdin, o.Out, func(at agreed, rest []byte) error {
		return sh.handOver(ctx, s, d, at, rest)
	})
	sh.superseded = func(ctx context.Context, must bool) bool { return d.successor(ctx) && pipe.closeFor(must) }
	if from == nil {
		return serve(ctx, s, pipe, nil)
	}
	pipe.session, pipe.rest = from.Session, from.Rest
	state, err := from.Session.state()
	if err != nil {
		return err
	}
	if from.Session.Initialized && from.Tools != toolsHash(ctx, s) {
		if _, err := io.WriteString(o.Out, toolsChanged); err != nil {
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
