package harness

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/daemon"
)

// WakeEvent names the hook that waits for mail and wakes an idle session (D195,
// D214). Harnesses with hooks run it under each of spec.wake; the plugins of the
// others start it (plugins/). How it starts the turn: cmd/a2p2/hookwake.go.
const WakeEvent = "Wake"

// hookTurn begins the prompt of a turn that a hook of Claude Code started.
const hookTurn = "<task-notification>"

// refuseWake says why the turn that a wake starts must end before the model
// runs, or "". The prompt hook of that turn is the place to ask: Claude Code
// tells SessionStart and StopFailure hooks no permission mode, the mode can
// change while a hook waits, and a hook outlives a turn that the person stops.
func refuseWake(in *hookInput, wake daemon.Wake) string {
	mode, _ := in.Mode.(string)
	path, _ := in.Transcript.(string)
	switch note := SettingNote("claude", wake, mode); {
	case note != "":
		return "[a2p2] Mail is waiting. " + note
	case stoppedByPerson(path):
		return "[a2p2] Mail is waiting. You stopped the last turn, so mail starts none until you type."
	}
	return ""
}

// stoppedByPerson reports whether the last message of a Claude Code transcript
// is the mark of an interrupted turn. The format is not documented (seen in
// 2.1.358); a file that cannot be read counts as not stopped.
func stoppedByPerson(path string) bool {
	const tail = 64 << 10
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	if size, err := f.Seek(0, io.SeekEnd); err != nil || size > tail {
		_, _ = f.Seek(-tail, io.SeekEnd)
	} else {
		_, _ = f.Seek(0, io.SeekStart)
	}
	b, _ := io.ReadAll(io.LimitReader(f, tail))
	for _, line := range slices.Backward(bytes.Split(b, []byte("\n"))) {
		var e struct {
			Type    string
			Message struct{ Content json.RawMessage }
		}
		if json.Unmarshal(line, &e) == nil && (e.Type == "user" || e.Type == "assistant") {
			return e.Type == "user" && bytes.Contains(e.Message.Content, []byte(`"[Request interrupted by user`))
		}
	}
	return false
}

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
func SessionMode(name string, o Options) string {
	switch name {
	case "opencode", "pi":
		return bypass
	case "agy":
		return agyMode(os.Getppid(), processLine, o)
	}
	return asks
}

// ModeNow is the mode at the time of a wake: the wait may have been long.
func ModeNow(name, mode string, o Options) string {
	if name == "agy" && mode == asks {
		return agySettingsMode(o)
	}
	return mode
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
		Chat    any `json:"conversationId"` // agy's name for it
		Mode    any `json:"permission_mode"`
	}
	_ = json.Unmarshal(stdin, &in)
	if w.Session, _ = in.Session.(string); w.Session == "" {
		w.Session, _ = in.Chat.(string)
	}
	w.Mode, _ = in.Mode.(string)
	return w
}

// canWake reports whether a hook of the file is a wake hook with all it needs.
func (h *hookFile) canWake(k claudeHook) bool {
	background := k.AsyncRewake
	switch h.spec.cli {
	case "agy":
		return strings.HasSuffix(k.Command, " "+StoppedEvent)
	case "codex":
		background = k.Async
	}
	return k.Type == "command" && background && k.Timeout == wakeHookSeconds && strings.HasSuffix(k.Command, " "+WakeEvent)
}
