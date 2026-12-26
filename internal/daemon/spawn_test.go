package daemon

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

func runWhere(t *testing.T, dir string, env []string) (wd, home string) {
	t.Helper()
	c := exec.Command(os.Args[0], "-test.run=^TestHelperReportsWhereItRuns$")
	c.Dir, c.Env = dir, append(slices.Clone(env), "A2P2_TEST_HELPER=where")
	out, err := c.Output()
	if err != nil {
		t.Fatalf("in %q: %v", dir, err)
	}
	wd, home, ok := strings.Cut(strings.TrimSpace(string(out)), "\n")
	if !ok {
		t.Fatalf("helper said %q", out)
	}
	return wd, home
}

func TestAnAutoStartedDaemonWorksInItsHome(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	cmd := daemonCmd(os.Args[0], home)
	if cmd.Dir != home || cmd.Args[1] != "daemon" || cmd.Env[len(cmd.Env)-1] != "A2P2_HOME="+home {
		t.Fatalf("dir %q, args %q, env ends %q", cmd.Dir, cmd.Args, cmd.Env[len(cmd.Env)-1])
	}
	if !slices.Equal(cmd.Env, append(os.Environ(), "A2P2_HOME="+home)) {
		t.Fatal("the environment is not the caller's with A2P2_HOME as given")
	}
	wd, got := runWhere(t, cmd.Dir, cmd.Env)
	want, err := os.Stat(home)
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(wd); err != nil || !os.SameFile(fi, want) {
		t.Errorf("working directory %q, want the home %s (%v)", wd, home, err)
	}
	if got != home {
		t.Errorf("A2P2_HOME %q, want %q", got, home)
	}

	rel := filepath.Join("..", "state")
	cmd = daemonCmd(os.Args[0], rel)
	if cmd.Dir != "" || !slices.Equal(cmd.Env, append(os.Environ(), "A2P2_HOME="+rel)) {
		t.Fatalf("relative home: dir %q, env ends %q", cmd.Dir, cmd.Env[len(cmd.Env)-1])
	}
}

func TestHelperReportsWhereItRuns(t *testing.T) {
	t.Parallel()
	if os.Getenv("A2P2_TEST_HELPER") != "where" {
		return
	}
	wd, err := os.Getwd()
	if err != nil {
		os.Exit(2)
	}
	fmt.Printf("%s\n%s\n", wd, os.Getenv("A2P2_HOME"))
	os.Exit(0)
}

func TestADaemonThatEndsAtStartIsToldAtOnceWithItsLastLine(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(logPath(home), []byte("a2p2: of an earlier start\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := startDaemon
	defer func() { startDaemon = old }()
	for _, tc := range []struct{ code, says, want string }{
		{"1", "{\"msg\":\"starting\"}\na2p2: listen unix: no room\n", "could not start: listen unix: no room (see " + logPath(home) + ")"},
		{"3", "", "could not start: exit status 3 (see "},
		{"4", "a2p2: old\n", store.ErrOldSchema.Error()},
		{"7", "a2p2: another daemon\n", "did not start; see "},
	} {
		startDaemon = func(home string) (<-chan error, error) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestHelperEndsAtStart$")
			cmd.Env = append(os.Environ(), "A2P2_TEST_HELPER=ends", "A2P2_TEST_CODE="+tc.code, "A2P2_TEST_SAYS="+tc.says)
			return launch(cmd, home)
		}
		began := time.Now()
		err := ensureReady(t.Context(), home, func(context.Context) error { return os.ErrNotExist })
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("exit %s: %v, want %q", tc.code, err, tc.want)
		}
		if waited := time.Since(began) >= daemonStart; waited != (tc.code == "7") {
			t.Errorf("exit %s: told after %s", tc.code, time.Since(began))
		}
	}
}

func TestHelperEndsAtStart(t *testing.T) {
	t.Parallel()
	if os.Getenv("A2P2_TEST_HELPER") != "ends" {
		return
	}
	fmt.Fprint(os.Stderr, os.Getenv("A2P2_TEST_SAYS"))
	code, _ := strconv.Atoi(os.Getenv("A2P2_TEST_CODE"))
	os.Exit(code)
}
