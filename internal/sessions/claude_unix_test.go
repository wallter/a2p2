//go:build unix

package sessions

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

// testPlaces is a user's home where no program is on PATH.
func testPlaces(t *testing.T, env map[string]string) places {
	home := t.TempDir()
	return places{home: home, installs: filepath.Join(home, ".a2p2/installs"), getenv: func(k string) string { return env[k] },
		lookPath: func(f string) (string, error) {
			if !filepath.IsAbs(f) {
				return "", fs.ErrNotExist
			}
			return exec.LookPath(f)
		}}
}

func write(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

// claudeAt installs a fake claude where Claude Code's installer puts it.
func claudeAt(t *testing.T, script string) places {
	p := testPlaces(t, nil)
	write(t, filepath.Join(p.home, ".local/bin/claude"), "#!/bin/sh\n"+script, 0o700)
	write(t, filepath.Join(p.home, ".claude/settings.json"), "{}", 0o600)
	return p
}

// As `claude agents --json` of 2.1.358 answered; the background ones after its documentation.
const claudeAnswer = `[
{"pid":1,"cwd":"/w/a","kind":"interactive","startedAt":1798153824981,"sessionId":"s1","name":"a-ca","status":"idle"},
{"pid":2,"cwd":"/w/b","kind":"interactive","startedAt":1798153824981,"sessionId":"s2","name":"b","status":"waiting","waitingFor":"permission prompt"},
{"pid":3,"cwd":"/w/c","kind":"interactive","startedAt":1798153824981,"sessionId":"s3","name":"c","status":"waiting","waitingFor":"input needed"},
{"pid":4,"cwd":"/w/d","kind":"background","id":"x","startedAt":1798153824981,"sessionId":"s4","name":"d","status":"busy","state":"working"},
{"cwd":"/w/e","kind":"background","id":"y","startedAt":1798153824981,"sessionId":"s5","state":"blocked"},
{"cwd":"/w/f","kind":"background","id":"z","startedAt":1798153824981,"sessionId":"s6","state":"new word"},
{"pid":7,"cwd":"/w/g","kind":"background","id":"v","startedAt":1798153824981,"sessionId":"s7","name":"g","status":"busy","state":"blocked"},
{"pid":8,"cwd":"/w/h","kind":"background","id":"w","startedAt":1798153824981,"sessionId":"s8","name":"h","status":"busy","state":"done"},
{"cwd":"/w/i","kind":"interactive","startedAt":0}]`

func TestClaudeSessionsAndTheirStates(t *testing.T) {
	t.Parallel()
	p := claudeAt(t, `[ "$*" = "agents --json" ] || exit 1
cat <<'END'
`+claudeAnswer+"\nEND\n")
	open, err := claude{p}.list(t.Context())
	if err != nil || len(open) != 8 {
		t.Fatalf("%+v %v", open, err)
	}
	want := []node.SessionState{node.SessionIdle, node.SessionPermission, node.SessionQuestion, node.SessionWorking, node.SessionQuestion, node.SessionUnknown, node.SessionQuestion, node.SessionWorking}
	for i, s := range open {
		if s.State != want[i] || s.ID != "s"+strconv.Itoa(i+1) || s.Started.Year() != 2026 || s.ByFolder {
			t.Errorf("%+v, want %s", s, want[i])
		}
	}
}

func TestClaudeThatDoesNotAnswerWellIsANote(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		script string
		want   string
	}{
		"garbage": {"echo hello", errUnreadable.Error()},
		"huge":    {"while :; do echo 0123456789012345678901234567890123456789012345678901234567890123456789; done", errUnreadable.Error()},
		"old":     {"echo unknown option --json >&2; exit 1", "its program failed (a version too old?)"},
	} {
		if open, err := (claude{claudeAt(t, c.script)}).list(t.Context()); err == nil || err.Error() != c.want || len(open) != 0 {
			t.Errorf("%s: %+v %v", name, open, err)
		}
	}
	if _, err := (claude{testPlaces(t, nil)}).list(t.Context()); err != errNotInstalled {
		t.Errorf("missing: %v", err)
	}
}

func TestAClaudeThatHangsEndsWithAllItStarted(t *testing.T) {
	t.Parallel()
	p := claudeAt(t, `sleep 300 & echo $! > "$0.child"; wait`)
	child := filepath.Join(p.home, ".local/bin/claude.child")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if b, _ := os.ReadFile(child); strings.HasSuffix(string(b), "\n") {
				cancel()
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	if _, err := (claude{p}).list(ctx); err != errSlow {
		t.Fatal(err)
	}
	b, err := os.ReadFile(child)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	for range 200 {
		if stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil && strings.Contains(string(stat), ") Z") {
			return // dead, and nobody has collected it yet
		}
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Error("the child of a claude that hung goes on")
}

// A service has neither the PATH nor the variables of a shell.
func TestEveryClaudeFolderIsAskedOnceAlsoByAService(t *testing.T) {
	t.Setenv("CLAUDE_CODE_SESSION_ID", "of-the-shell")
	p := claudeAt(t, `echo "$CLAUDE_CONFIG_DIR|$CLAUDE_CODE_SESSION_ID|${PATH%%:*}" >> "$0.log"; echo '[]'`)
	other := filepath.Join(p.home, "second")
	write(t, filepath.Join(other, ".claude.json"), "{}", 0o600)
	write(t, filepath.Join(p.installs, "claude-0011.json"), `{"file":"`+other+`/.claude.json"}`, 0o600)
	write(t, filepath.Join(p.installs, "claude-0022.json"), `{"file":"/gone/.claude.json"}`, 0o600)
	write(t, filepath.Join(p.installs, "claude-0033.json"), `nonsense`, 0o600)
	p.getenv = func(string) string { return other } // the same again
	if _, err := (claude{p}).list(t.Context()); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(p.home, ".local/bin")
	b, _ := os.ReadFile(filepath.Join(bin, "claude.log"))
	if want := []string{"||" + bin, other + "||" + bin}; !slices.Equal(strings.Fields(string(b)), want) {
		t.Errorf("asked %q, want %q", b, want)
	}
}
