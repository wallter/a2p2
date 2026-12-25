package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

// claude reads `claude agents --json`, which Claude Code documents for this
// (tried with 2.1.358). It is one short process per configuration folder; it
// starts no session and no supervisor.
type claude struct{ p places }

const claudeConfigDir = "CLAUDE_CONFIG_DIR"

func (claude) name() string { return "claude" }

func (c claude) list(ctx context.Context) ([]node.LiveSession, error) {
	usual := filepath.Join(c.p.home, ".claude")
	return each(ctx, c.p.configs(".claude", claudeConfigDir, "claude-*.json"), func(ctx context.Context, dir string) ([]node.LiveSession, error) {
		if dir == usual {
			dir = "" // named, it would look for more of its files there
		}
		return c.in(ctx, dir)
	})
}

// in lists the sessions of one configuration folder; empty: the usual one.
func (c claude) in(ctx context.Context, dir string) ([]node.LiveSession, error) {
	program, err := c.p.program("claude")
	if err != nil {
		return nil, err
	}
	out, err := run(ctx, claudeEnv(os.Environ(), program, dir), program, "agents", "--json")
	if err != nil {
		return nil, err
	}
	return claudeSessions(out)
}

// claudeEnv leaves out what a daemon started inside a session has of it.
func claudeEnv(env []string, program, dir string) []string {
	path := ""
	env = slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			path = v
			return true
		}
		return strings.HasPrefix(kv, "CLAUDE")
	})
	// A program installed with npm needs the node beside it.
	env = append(env, "PATH="+filepath.Dir(program)+string(os.PathListSeparator)+path, "DISABLE_AUTOUPDATER=1")
	if dir != "" {
		env = append(env, claudeConfigDir+"="+dir)
	}
	return env
}

func claudeSessions(b []byte) ([]node.LiveSession, error) {
	var in []struct {
		Cwd, SessionID, Name      string
		State, Status, WaitingFor string
		StartedAt                 float64
	}
	if json.Unmarshal(b, &in) != nil {
		return nil, errUnreadable
	}
	var out []node.LiveSession
	for _, x := range in {
		if x.SessionID == "" {
			continue
		}
		s := node.LiveSession{ID: x.SessionID, Folder: x.Cwd, Name: x.Name, Started: fromMillis(x.StartedAt), State: node.SessionUnknown}
		switch {
		case x.Status == "waiting":
			s.State = node.SessionQuestion
			switch x.WaitingFor {
			case "permission prompt":
				s.State = node.SessionPermission
			case "sandbox request":
				s.State, s.Doing = node.SessionPermission, x.WaitingFor
			case "input needed":
			default:
				s.Doing = x.WaitingFor
			}
		case x.State == "blocked": // a background session that needs the person
			s.State = node.SessionQuestion
		case x.Status == "busy", x.Status == "" && x.State == "working":
			s.State = node.SessionWorking
		case x.Status == "idle":
			s.State = node.SessionIdle
		}
		out = append(out, s)
	}
	return out, nil
}

// run returns what a program prints. The program and all it started end with ctx.
func run(ctx context.Context, env []string, program string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Env, cmd.Dir = env, string(filepath.Separator) // a folder without settings of its own
	cmd.WaitDelay = 500 * time.Millisecond
	ownGroup(cmd)
	out := &limited{}
	cmd.Stdout = out
	switch err := cmd.Run(); {
	case ctx.Err() != nil:
		return nil, errSlow
	case out.over:
		return nil, errUnreadable
	case err != nil:
		return nil, errors.New("its program failed (a version too old?)")
	}
	return out.b.Bytes(), nil
}

type limited struct {
	b    bytes.Buffer
	over bool
}

func (l *limited) Write(p []byte) (int, error) {
	if l.b.Len()+len(p) > maxBytes {
		l.over = true
		return 0, errUnreadable
	}
	return l.b.Write(p)
}
