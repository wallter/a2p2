package harness

import (
	"encoding/json"
	"os"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/daemon"
)

// WakeEvent names the Stop hook that waits for mail and wakes an idle Claude
// Code session by exiting 2 (asyncRewake, D195).
const WakeEvent = "Wake"

// wakeExec makes the hook replace the shell Claude Code runs it in, so that
// its parent is Claude Code and it notices when that is gone.
const wakeExec = "exec "

const wakeHookSeconds = 7 * 24 * 60 * 60 // the longest a2p2 waits anywhere

// Wakes reports whether the wake hook waits in this session: an interactive
// one, since claude -p does not end while a hook waits. Only this function
// looks at the permission mode; "" is a mode the caller does not know.
func Wakes(setting daemon.Wake, mode string) bool {
	return os.Getenv("CLAUDE_CODE_ENTRYPOINT") == "cli" && setting != daemon.WakeOff &&
		(mode != "bypassPermissions" || setting == daemon.WakeAlways)
}

// WakeInstalled reports whether the wake hook is in Claude Code's settings.
func WakeInstalled(o Options) bool {
	h, err := loadHooks("claude", o)
	if err != nil {
		return false
	}
	stop, _ := h.array("Stop")
	return slices.ContainsFunc(stop, canWake)
}

// canWake reports whether a Stop entry holds a wake hook with all it needs.
func canWake(entry json.RawMessage) bool {
	var e struct {
		Hooks []struct {
			Type, Command string
			Timeout       int
			AsyncRewake   bool
		}
	}
	_ = json.Unmarshal(entry, &e)
	for _, h := range e.Hooks {
		if h.Type == "command" && h.AsyncRewake && h.Timeout == wakeHookSeconds &&
			isOurs("claude", h.Command) && strings.HasSuffix(h.Command, " "+WakeEvent) {
			return true
		}
	}
	return false
}
