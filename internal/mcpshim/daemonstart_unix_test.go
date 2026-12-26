//go:build unix

package mcpshim

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
)

// installedA2P2 is a command that says it is version and notes other calls.
func installedA2P2(t *testing.T, dir, version, status string) (path, ran string) {
	t.Helper()
	path, ran = filepath.Join(dir, "a2p2-"+version), filepath.Join(dir, "ran-"+version)
	script := "#!/bin/sh\nif [ \"$1\" = version ]; then echo '{\"version\":\"" + version + "\"}'; exit; fi\necho \"$A2P2_HOME $*\" >> '" + ran + "'\n" + status + "\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path, ran
}

func stoppedStarter(dir, command, last string) *daemonStarter {
	return &daemonStarter{Program: Program{Home: dir, Command: command}, cl: localapi.NewClient(filepath.Join(dir, "sock")), last: last, turn: make(chan struct{}, 1)}
}

func TestAnMCPServerThatOutlivedAnUpgradeStartsTheInstalledVersion(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	older, ranOlder := installedA2P2(t, dir, "v1.0.0", "")
	newer, ranNewer := installedA2P2(t, dir, "v1.1.0", "")
	link := filepath.Join(dir, "a2p2")
	if err := os.Symlink(older, link); err != nil {
		t.Fatal(err)
	}
	s := stoppedStarter(dir, link, "v1.0.0")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(newer, link); err != nil {
		t.Fatal(err)
	}
	if err := s.ensure(t.Context()); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(ranNewer); string(b) != dir+" status --fingerprint\n" {
		t.Fatalf("the new version ran %q", b)
	}
	if _, err := os.Stat(ranOlder); err == nil {
		t.Fatal("the old version ran")
	}
}

func TestAToolCallDoesNotStartADaemonOlderThanTheOneItLastSaw(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	older, ran := installedA2P2(t, dir, "v1.0.0", "")
	err := stoppedStarter(dir, older, "v1.1.0").ensure(t.Context())
	if err == nil || !strings.Contains(err.Error(), "v1.1.0") || !strings.Contains(err.Error(), older) {
		t.Fatal(err)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Fatal("it started the older daemon")
	}
}

func TestAToolCallSaysWhyTheInstalledA2P2CouldNotStartTheDaemon(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	command, _ := installedA2P2(t, dir, "v1.0.0", "echo 'a2p2: the disk is full' >&2; exit 1")
	if err := stoppedStarter(dir, command, "").ensure(t.Context()); err == nil || !strings.HasSuffix(err.Error(), "could not start it: the disk is full") {
		t.Fatal(err)
	}
}

func TestACancelledToolCallDoesNotWaitForTheStartOfAnother(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	command, ran := installedA2P2(t, dir, "v1.0.0", "")
	s := stoppedStarter(dir, command, "")
	s.turn <- struct{}{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.ensure(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Fatal("the cancelled call started a daemon")
	}
}
