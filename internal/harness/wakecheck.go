package harness

import (
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/daemon"
)

// Check.Status of a line that is no pass or failure.
const (
	StatusNo         = "no"          // the answer to the line's question; nothing is broken
	StatusNotChecked = "not_checked" // nothing is known
)

const codexRecipe = "https://github.com/wallter/a2p2/blob/main/docs/HARNESSES.md#codex-wake"

// wakeCheck answers whether mail can wake an idle session of a harness that
// a2p2 is installed in: how, or why not and what to do.
func wakeCheck(name string, o Options) Check {
	c := Check{Name: name + " wakes when idle", Status: StatusNo}
	const betweenSteps = "nothing to set up: the agent calls inbox between steps"
	switch name {
	case "claude":
		claudeWake(&c, o)
	case "codex":
		c.Info = "no: only while a watcher that a person runs is open"
		c.Fix = "set up the watcher: " + codexRecipe
	case "agy":
		c.Info = "no, unless the agent runs a2p2 wait in the background; nothing starts it for the agent"
		c.Fix = "tell the agent to run a2p2 wait in the background after each turn"
	case "hermes":
		c.Info = "no, unless the agent runs a2p2 wait >/dev/null in the background with notify_on_complete"
		c.Fix = "tell the agent to do that after each turn"
	default:
		c.Info, c.Fix = "no: a2p2 has no way to wake it yet", betweenSteps
		return c
	}
	if on := o.Waiting[name]; name != "claude" && len(on) > 0 {
		c.OK, c.Status, c.Fix = true, "", ""
		c.Info = "yes, while a2p2 wait is open: now for " + strings.Join(on[:min(len(on), maxNamed)], ", ") + plusMore(len(on))
		if name == "codex" {
			c.Info += ", if it runs with --notify-to (doctor cannot see that)"
		}
	}
	return c
}

func claudeWake(c *Check, o Options) {
	files := claudeSettings(o)
	disabled := hooksDisabled(files)
	path, cmd := wakeHook(files, o)
	switch {
	case o.Wake == daemon.WakeOff:
		c.Info, c.Fix = `no: "wake" is "off" in config.json`, `remove "wake" from config.json`
		return
	case disabled != "":
		c.Info, c.Fix = `no: "disableAllHooks" is on in `+disabled, `remove "disableAllHooks" there`
		return
	case cmd == "":
		c.Info, c.Fix = "no: no settings file has a working wake hook", "a2p2 install claude"
		return
	}
	prog, exists, same := program(cmd, o)
	c.Status = ""
	switch {
	case !exists:
		c.Info, c.Fix = "no: the wake hook in "+path+" runs "+prog+", which is not there", "a2p2 install claude, or correct that path"
	case !same:
		c.Info, c.Fix = "not sure: the wake hook in "+path+" runs another a2p2: "+prog, "a2p2 install claude, or correct that path"
	default:
		c.OK = true
		c.Info = "yes, once the agent has used a2p2, by the hook in " + path + "; in a folder that several agents use, only a session started with A2P2_NAME"
		if o.Wake != daemon.WakeAlways {
			c.Info += "; not a session that skips permission prompts (doctor cannot see that)"
		}
	}
}

// wakeHook finds the hook that wakes a session in the settings that apply.
// Claude Code runs the hooks of all of them, so one that can run is preferred.
func wakeHook(files []*hookFile, o Options) (path, cmd string) {
	best := -1
	for _, h := range files {
		for _, found := range h.ourCommands("Stop", canWake) {
			rank := 0
			if _, exists, same := program(found, o); same {
				rank = 2
			} else if exists {
				rank = 1
			}
			if rank > best {
				best, path, cmd = rank, h.path, found
			}
		}
	}
	return path, cmd
}

// missingWake lists the events for which no settings file has the wake hook.
func missingWake(files []*hookFile) (events []string) {
	for _, event := range specs["claude"].wake {
		if !slices.ContainsFunc(files, func(h *hookFile) bool { return len(h.ourCommands(event, canWake)) > 0 }) {
			events = append(events, event)
		}
	}
	return events
}

// WakeInstalled reports whether Claude Code's settings for this directory have
// a wake hook that can run.
func WakeInstalled(o Options) bool {
	files := claudeSettings(o)
	_, cmd := wakeHook(files, o)
	if cmd == "" || hooksDisabled(files) != "" {
		return false
	}
	_, exists, _ := program(cmd, o)
	return exists
}

// projectHook returns the unread-notice hook of the project's own settings.
func projectHook(o Options, user string) (path, cmd string) {
	for _, h := range claudeSettings(o) {
		if h.path == user {
			continue
		}
		if cmds := h.ourCommands(specs["claude"].first, func(h claudeHook) bool { return h.Type == "command" }); len(cmds) > 0 {
			return h.path, cmds[len(cmds)-1]
		}
	}
	return "", ""
}

func notChecked(name, cli string) *Check {
	return &Check{Name: name, Status: StatusNotChecked,
		Info: "not checked: installed by a2p2, but " + cli + " is not on PATH", Fix: "run a2p2 doctor where " + cli + " is on PATH"}
}
