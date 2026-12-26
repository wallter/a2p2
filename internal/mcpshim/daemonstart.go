package mcpshim

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// daemonStartFor bounds the start of a daemon in a tool call. With the longest
// wait_seconds most harnesses get (30 s) it stays under their 60 s per call.
const daemonStartFor = 20 * time.Second

const versionProbeFor = 2 * time.Second

// Program is the a2p2 command that this server runs as.
type Program struct {
	Home    string
	Version string
	// Command is the full path of the a2p2 now installed where this one was
	// started from.
	Command string
	// Replace runs Command in this process and returns only if that failed. It
	// is nil where the system cannot do that.
	Replace func() error
}

// daemonStarter starts the daemon for a tool call after a2p2 stop. It runs the
// a2p2 command now installed where this server was started from, so the start is
// the CLI's own and an MCP server that outlived an upgrade starts the new one.
// Its command is also the one that such a server goes over to.
type daemonStarter struct {
	Program
	cl *localapi.Client

	turn chan struct{} // held by the call that looks for the daemon
	last string        // the version of the daemon last seen

	kept keptBy
	next os.FileInfo // the installed a2p2 that can take over
}

func sameFile(a, b os.FileInfo) bool {
	return a != nil && os.SameFile(a, b) && a.ModTime().Equal(b.ModTime())
}

// keptBy is an installed a2p2 that could not take over, for a daemon version.
type keptBy struct {
	daemon string
	file   os.FileInfo
}

// replace starts the installed a2p2 in this process.
func (s *daemonStarter) replace() error {
	if !s.unchanged() && !s.successor(context.Background()) {
		return errors.New("the installed a2p2 changed again")
	}
	return s.Replace()
}

// successor reports whether the installed a2p2 is the version the daemon was
// last seen to be and can go on with this server's session. This one is not that
// version, so the next cannot find a successor for the same daemon again.
func (s *daemonStarter) successor(ctx context.Context) bool {
	select {
	case s.turn <- struct{}{}:
		defer func() { <-s.turn }()
	case <-ctx.Done():
		return false
	}
	if s.last == "" || s.last == s.Version {
		return false
	}
	file, err := os.Stat(s.Command)
	if err != nil {
		return false
	}
	if k := s.kept; k.daemon == s.last && sameFile(k.file, file) {
		return false
	}
	ctx, stop := context.WithTimeout(ctx, versionProbeFor)
	defer stop()
	next, err := s.installed(ctx)
	if err != nil {
		slog.Warn("cannot ask the installed a2p2 for its version", "err", err)
		return false
	}
	if next.Version == s.last && next.Handover == HandoverFormat {
		s.next = file
		return true
	}
	s.kept = keptBy{s.last, file}
	return false
}

// unchanged reports whether the a2p2 that successor found is still installed.
func (s *daemonStarter) unchanged() bool {
	s.turn <- struct{}{}
	defer func() { <-s.turn }()
	file, err := os.Stat(s.Command)
	return err == nil && sameFile(s.next, file)
}

type installedVersion struct {
	Version  string `json:"version"`
	Handover int    `json:"mcp_handover"`
}

func (s *daemonStarter) installed(ctx context.Context) (v installedVersion, err error) {
	out, err := s.run(ctx, "version", "--json")
	if err != nil {
		return v, err
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return v, fmt.Errorf("%s does not say its version: %w", s.Command, err)
	}
	return v, nil
}

func newDaemonStarter(ctx context.Context, cl *localapi.Client, p Program) *daemonStarter {
	s := &daemonStarter{Program: p, cl: cl, turn: make(chan struct{}, 1)}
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
	installed, err := s.installed(ctx)
	if err != nil {
		return err
	}
	if localapi.CompareVersions(s.last, installed.Version) > 0 {
		return fmt.Errorf("the daemon was %s and %s is the older %s. Run a2p2 status with the newer a2p2 to start it", s.last, s.Command, installed.Version)
	}
	// Any command that needs the daemon starts it; this one only reads its id.
	if _, err = s.run(ctx, "status", "--fingerprint"); err == nil {
		_ = s.probe(ctx)
	}
	return err
}

// run runs the installed a2p2. Its output never reaches this process's stdout,
// which carries the MCP protocol.
func (s *daemonStarter) run(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, s.Command, args...)
	cmd.Env = append(os.Environ(), "A2P2_HOME="+s.Home)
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
