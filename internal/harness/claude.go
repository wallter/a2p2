package harness

import (
	"bytes"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/wallter/a2p2/internal/daemon"
)

var claudeSpec = spec{
	name:    "claude",
	file:    []string{".claude", "settings.json"},
	mcpFile: []string{".claude.json"},
	add:     []string{"--transport", "stdio", "--scope", "user"},
	remove:  []string{"--scope", "user"},
	first:   "UserPromptSubmit",
	wake:    []string{"Stop", "SessionStart", "StopFailure"},
}

// claudeConfigDir is Claude Code's variable for another configuration folder,
// such as that of a second account. It then keeps .claude.json there too.
const claudeConfigDir = "CLAUDE_CONFIG_DIR"

// recordKey is the name an install record is kept under: each configuration
// folder of Claude Code is an install of its own.
func recordKey(name string, o Options) string {
	if name != "claude" || o.HomeDir != "" || os.Getenv(claudeConfigDir) == "" {
		return name
	}
	dir, err := envOr(o, claudeConfigDir)
	if err != nil {
		dir = os.Getenv(claudeConfigDir) // configFile reports it
	}
	sum := sha512.Sum384([]byte(dir))
	return name + "-" + hex.EncodeToString(sum[:4])
}

// projectDir is where the session's own settings files are looked for.
func (o Options) projectDir() string {
	if o.Dir != "" || o.HomeDir != "" {
		return o.Dir
	}
	if dir := os.Getenv("CLAUDE_PROJECT_DIR"); dir != "" {
		return dir
	}
	dir, _ := os.Getwd()
	return dir
}

// claudeSettings are the settings files that apply in the current directory,
// the one that wins first. Install writes only the last, the user's. Files
// that cannot be read are left out.
func claudeSettings(o Options) []*hookFile {
	user, err := configFile(o, claudeSpec.file)
	if err != nil {
		return nil
	}
	var paths []string
	if dir := o.projectDir(); dir != "" {
		paths = append(paths, filepath.Join(dir, ".claude", "settings.local.json"), filepath.Join(dir, ".claude", "settings.json"))
	}
	paths = append(slices.DeleteFunc(paths, func(p string) bool { return p == user }), user)
	var out []*hookFile
	for _, p := range paths {
		if h, err := loadHookFile(p, claudeSpec); err == nil && h.existed {
			out = append(out, h)
		}
	}
	return out
}

// hooksDisabled names the settings file that turns all hooks off, if one does.
func hooksDisabled(files []*hookFile) string {
	for _, h := range files {
		raw, ok := h.doc["disableAllHooks"]
		var off bool
		if ok && json.Unmarshal(raw, &off) == nil {
			if off {
				return h.path
			}
			return ""
		}
	}
	return ""
}

// projectHook returns the unread-notice hook of the project's own settings.
func projectHook(o Options, user string) (path, cmd string) {
	for _, h := range claudeSettings(o) {
		if h.path == user {
			continue
		}
		if cmds := h.ourCommands(claudeSpec.first, func(h claudeHook) bool { return h.Type == "command" }); len(cmds) > 0 {
			return h.path, cmds[len(cmds)-1]
		}
	}
	return "", ""
}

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
