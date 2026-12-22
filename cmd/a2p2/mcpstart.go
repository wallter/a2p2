package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// daemonStartFor bounds the start of a daemon in a tool call. With the longest
// wait_seconds most harnesses get (30 s) it stays under their 60 s per call.
const daemonStartFor = 20 * time.Second

// daemonStarter starts the daemon for a tool call after a2p2 stop. It runs the
// a2p2 command now installed where this server was started from, so the start is
// the CLI's own and an MCP server that outlived an upgrade starts the new one.
type daemonStarter struct {
	cl      *localapi.Client
	home    string
	command string

	turn chan struct{} // held by the call that looks for the daemon
	last string        // the version of the daemon last seen
}

func newDaemonStarter(ctx context.Context, cl *localapi.Client, home string) *daemonStarter {
	s := &daemonStarter{cl: cl, home: home, command: startedAs(os.Args[0]), turn: make(chan struct{}, 1)}
	_ = s.probe(ctx)
	return s
}

func (s *daemonStarter) probe(ctx context.Context) error {
	ctx, stop := context.WithTimeout(ctx, versionProbeFor)
	defer stop()
	v, err := s.cl.DaemonVersion(ctx)
	if err == nil {
		s.last = v.Version
	}
	return err
}

// startedAs is the full path of the command this process was started by, its
// links not followed: os.Executable on Linux names the old file after a link
// was moved to a new version.
func startedAs(arg0 string) string {
	path, err := exec.LookPath(arg0)
	if err == nil {
		path, err = filepath.Abs(path)
	}
	if err != nil {
		path, _ = os.Executable()
	}
	return path
}

// ensure returns once a daemon runs. A daemon that is slow to answer runs.
// Calls that come together take turns, and daemonStartFor counts from the
// moment a call begins, so none waits for the failed starts of the others.
func (s *daemonStarter) ensure(call context.Context) error {
	ctx, cancel := context.WithTimeout(call, daemonStartFor)
	defer cancel()
	var err error
	select {
	case s.turn <- struct{}{}:
		defer func() { <-s.turn }()
		if err = s.probe(ctx); err == nil || ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			return nil
		}
		if ctx.Err() == nil {
			err = s.start(ctx)
		}
	case <-ctx.Done():
		err = errors.New("another tool call is still trying")
	}
	switch {
	case call.Err() != nil:
		return call.Err()
	case err == nil:
		return nil
	}
	return &localapi.Error{Code: node.ErrorUnavailable, Retryable: true, Cause: err,
		Msg: "the a2p2 daemon is not running and this tool call could not start it: " + err.Error()}
}

func (s *daemonStarter) start(ctx context.Context) error {
	out, err := s.run(ctx, "version", "--json")
	if err != nil {
		return err
	}
	var installed struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(out, &installed); err != nil {
		return fmt.Errorf("%s does not say its version: %w", s.command, err)
	}
	if newer, _ := daemonVersionNote(s.last, installed.Version); newer > 0 {
		return fmt.Errorf("the daemon was %s and %s is the older %s. Run a2p2 status with the newer a2p2 to start it", s.last, s.command, installed.Version)
	}
	// Any command that needs the daemon starts it; this one only reads its id.
	_, err = s.run(ctx, "status", "--fingerprint")
	return err
}

// run runs the installed a2p2. Its output never reaches this process's stdout,
// which carries the MCP protocol.
func (s *daemonStarter) run(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, s.command, args...)
	cmd.Env = append(os.Environ(), "A2P2_HOME="+s.home)
	cmd.WaitDelay = time.Second
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	out, err := cmd.Output()
	switch {
	case err == nil:
		return out, nil
	case ctx.Err() != nil:
		return nil, fmt.Errorf("a2p2 %s did not finish in time", args[0])
	}
	if said := strings.TrimPrefix(strings.TrimSpace(errOut.String()), "a2p2: "); said != "" {
		return nil, errors.New(said)
	}
	return nil, err
}
