package harness

import (
	"encoding/json"
	"os"
	"strings"

	"github.com/wallter/a2p2/internal/daemon"
)

// WakeEvent names the hook that waits for mail and wakes an idle session (D195,
// D214). Harnesses with hooks run it under each of spec.wake; the plugins of the
// others start it (plugins/). How it starts the turn: cmd/a2p2/hookwake.go.
const WakeEvent = "Wake"

// wakeExec makes a hook that waits replace the shell Claude Code runs it in, so that
// its parent is Claude Code and it notices when that is gone.
const wakeExec = "exec "

const waitHookSeconds = 7 * 24 * 60 * 60 // the longest a2p2 waits anywhere

// Wakes is the one rule for whether mail may start a turn in a session: not
// with "wake": "off", and never one that nobody watches (claude -p does not end
// while a hook waits).
func Wakes(name string, setting daemon.Wake) bool {
	return setting != daemon.WakeOff && (name != "claude" || os.Getenv("CLAUDE_CODE_ENTRYPOINT") == "cli")
}

// WakeSession is the session that a wake hook is told on stdin it runs in.
func WakeSession(stdin []byte) string {
	var in struct {
		Session any `json:"session_id"`
	}
	_ = json.Unmarshal(stdin, &in)
	session, _ := in.Session.(string)
	return session
}

// canWake reports whether a hook of the file is a wake hook with all it needs.
func (h *hookFile) canWake(k claudeHook) bool {
	background := k.AsyncRewake
	if h.spec.name == "codex" {
		background = k.Async
	}
	return k.Type == "command" && background && k.Timeout == waitHookSeconds && strings.HasSuffix(k.Command, " "+WakeEvent)
}
