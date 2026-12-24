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

// wakeExec makes the hook replace the shell Claude Code runs it in, so that
// its parent is Claude Code and it notices when that is gone.
const wakeExec = "exec "

const wakeHookSeconds = 7 * 24 * 60 * 60 // the longest a2p2 waits anywhere

// The permission modes a2p2 tells apart. The first is Claude Code's and Codex's
// own name; any other name of theirs is one that asks.
const (
	bypass  = "bypassPermissions"
	asks    = "default"
	unknown = ""
)

// Wakes is the one rule for whether mail may start a turn in a session: never
// one that nobody watches (claude -p does not end while a hook waits), and one
// that asks for no permission only with "always".
func Wakes(name string, setting daemon.Wake, mode string) bool {
	if setting == daemon.WakeOff || name == "claude" && os.Getenv("CLAUDE_CODE_ENTRYPOINT") != "cli" {
		return false
	}
	return setting == daemon.WakeAlways || !asksNothing(name, mode) // the default until the owner decides (D214)
}

// asksNothing takes an unknown mode for one that asks nothing. Only Claude Code
// may leave it open here: its prompt hook asks again in the turn (refuseWake).
func asksNothing(name, mode string) bool {
	return mode == bypass || mode == unknown && name != "claude"
}

// SessionMode is the mode as far as a2p2 sees it without the harness's word:
// OpenCode asks nothing by default, and Pi never asks. Claude Code, Codex and
// Hermes tell their hook, so here they count as asking.
func SessionMode(name string) string {
	switch name {
	case "opencode", "pi":
		return bypass
	}
	return asks
}

// SettingNote says that the setting is why mail does not wake a session, or "".
func SettingNote(name string, setting daemon.Wake, mode string) string {
	why := "it asks for no permission"
	if mode == unknown {
		why = "a2p2 cannot tell whether it asks for permission"
	}
	switch {
	case setting == daemon.WakeOff:
		return `Mail does not wake this session: "wake" is "off" in a2p2's config.json.`
	case setting != daemon.WakeAlways && asksNothing(name, mode):
		return `Mail does not wake this session, because ` + why + `. To change that, the person sets "wake": "always" in a2p2's config.json.`
	}
	return ""
}

// WakeCall is what a wake hook is told about its session on stdin.
type WakeCall struct{ Session, Mode string }

func ReadWakeCall(stdin []byte) (w WakeCall) {
	var in struct {
		Session any `json:"session_id"`
		Mode    any `json:"permission_mode"`
	}
	_ = json.Unmarshal(stdin, &in)
	w.Session, _ = in.Session.(string)
	w.Mode, _ = in.Mode.(string)
	return w
}

// canWake reports whether a hook of the file is a wake hook with all it needs.
func (h *hookFile) canWake(k claudeHook) bool {
	background := k.AsyncRewake
	if h.spec.name == "codex" {
		background = k.Async
	}
	return k.Type == "command" && background && k.Timeout == wakeHookSeconds && strings.HasSuffix(k.Command, " "+WakeEvent)
}
