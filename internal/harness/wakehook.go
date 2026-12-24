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

// WakeEvent names the hook that waits for mail and wakes an idle session. In
// Claude Code it runs under each of spec.wake and exits 2 (asyncRewake, D195).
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
	switch {
	case !Wakes(wake, mode):
		return `[a2p2] Mail is waiting. It starts no turn here: a session that skips permission prompts needs "wake": "always" in a2p2's config.json.`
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

// Wakes reports whether the wake hook waits in this session: an interactive
// one, since claude -p does not end while a hook waits. Only this function
// looks at the permission mode; "" is one the caller does not know (refuseWake).
func Wakes(setting daemon.Wake, mode string) bool {
	return os.Getenv("CLAUDE_CODE_ENTRYPOINT") == "cli" && setting != daemon.WakeOff &&
		(mode != "bypassPermissions" || setting == daemon.WakeAlways)
}

// canWake reports whether a hook is a wake hook with all it needs.
func canWake(h claudeHook) bool {
	return h.Type == "command" && h.AsyncRewake && h.Timeout == wakeHookSeconds &&
		isOurs("claude", h.Command) && strings.HasSuffix(h.Command, " "+WakeEvent)
}
