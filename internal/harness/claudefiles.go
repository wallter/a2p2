package harness

import (
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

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
	user, err := configFile(o, specs["claude"].file)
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
		if h, err := loadHookFile(p, specs["claude"]); err == nil && h.existed {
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

// claudeHook is one hook of a settings file's entry, in Codex too.
type claudeHook struct {
	Type, Command      string
	Timeout            int
	AsyncRewake, Async bool
}

func claudeHooks(entry json.RawMessage) []claudeHook {
	var e struct{ Hooks []claudeHook }
	_ = json.Unmarshal(entry, &e)
	return e.Hooks
}

// ourCommands returns the commands of a file's a2p2 hooks of an event that fit.
func (h *hookFile) ourCommands(event string, fits func(claudeHook) bool) (found []string) {
	entries, _ := h.array(event)
	if h.spec.named {
		for _, raw := range h.doc {
			var more []json.RawMessage
			if evs, ok := jsonObject(raw); ok && json.Unmarshal(evs[event], &more) == nil {
				entries = append(entries, more...)
			}
		}
	}
	for _, e := range entries {
		hooks := claudeHooks(e)
		if !h.spec.nested {
			var flat claudeHook
			_ = json.Unmarshal(e, &flat)
			hooks = []claudeHook{flat}
		}
		for _, hook := range hooks {
			if isOurs(h.spec.cli, hook.Command) && fits(hook) {
				found = append(found, hook.Command)
			}
		}
	}
	return found
}

// program resolves the program a hook's command runs: ok is false if there is
// none, and same tells whether it is this a2p2.
func program(cmd string, o Options) (path string, ok, same bool) {
	path, _, _ = firstWord(strings.TrimPrefix(cmd, wakeExec))
	if o.Binary != "" && path == o.Binary {
		return path, true, true
	}
	for _, prefix := range []string{"~/", "$HOME/", "${HOME}/"} {
		if rest, cut := strings.CutPrefix(path, prefix); cut {
			if home, err := o.home(); err == nil {
				path = filepath.Join(home, rest)
			}
		}
	}
	if !strings.Contains(path, "/") {
		found, err := o.lookPath(path)
		if err != nil {
			return path, false, false
		}
		path = found
	}
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() || fi.Mode()&0o111 == 0 {
		return path, false, false
	}
	own, err := os.Stat(o.Binary)
	return path, true, err == nil && os.SameFile(fi, own)
}
