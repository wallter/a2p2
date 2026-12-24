package harness

import (
	"slices"

	"github.com/wallter/a2p2/internal/daemon"
)

// Check.Status of a line that is no pass or failure.
const (
	StatusNo         = "no"          // the answer to the line's question; nothing is broken
	StatusNotChecked = "not_checked" // nothing is known
)

// wakeCheck answers whether mail can wake an idle session of a harness that
// a2p2 is installed in: how, or why not and what to do.
func wakeCheck(name string, o Options) Check {
	c := Check{Name: name + " wakes when idle", Status: StatusNo, Fix: "a2p2 install " + name}
	if a, ok := adapters[name]; ok {
		return a.wakeCheck(c, name, o)
	}
	files := wakeFiles(name, o)
	disabled := ""
	if name == "claude" {
		disabled = hooksDisabled(files)
	}
	path, cmd := wakeHook(files, o)
	settings := asks
	if name == "agy" {
		settings = agySettingsMode(o)
	}
	switch {
	case o.Wake == daemon.WakeOff:
		c.Info, c.Fix = `no: "wake" is "off" in config.json`, `remove "wake" from config.json`
		return c
	case disabled != "":
		c.Info, c.Fix = `no: "disableAllHooks" is on in `+disabled, `remove "disableAllHooks" there`
		return c
	case cmd == "":
		c.Info = "no: no settings file has a working wake hook"
		return c
	case o.Wake != daemon.WakeAlways && asksNothing(name, settings):
		c.Info, c.Fix = "no: "+agyNoPermission[settings], `to change that, set "wake": "always" in a2p2's config.json`
		return c
	}
	c.Status = ""
	switch prog, exists, same := program(cmd, o); {
	case !exists:
		c.Info, c.Fix = "no: the wake hook in "+path+" runs "+prog+", which is not there", c.Fix+", or correct that path"
	case !same:
		c.Info, c.Fix = "not sure: the wake hook in "+path+" runs another a2p2: "+prog, c.Fix+", or correct that path"
	default:
		c.OK, c.Fix = true, ""
		c.Info = "yes, once the agent has used a2p2, by the hook in " + path + ""
		if name == "codex" {
			c.Info += "; after you approved the hook with /hooks"
		}
		if o.Wake != daemon.WakeAlways {
			c.Info += notEvery(name)
		}
	}
	return c
}

func notEvery(name string) string {
	if name == "agy" {
		return "; not a session that asks for no permission, or where a2p2 cannot tell (whoami in the session says which)"
	}
	return "; not a session that asks for no permission (doctor cannot see that)"
}

var agyNoPermission = map[string]string{
	bypass:  "agy's settings let every tool run without asking",
	unknown: "a2p2 cannot read in agy's settings whether agy asks for permission",
}

// wakeCheck is the same answer for a harness that a plugin wakes.
func (a fileAdapter) wakeCheck(c Check, name string, o Options) Check {
	some, same, err := a.pluginState(o)
	todo := ""
	if a.todo != nil {
		todo = a.todo(o)
	}
	switch {
	case o.Wake == daemon.WakeOff:
		c.Info, c.Fix = `no: "wake" is "off" in config.json`, `remove "wake" from config.json`
	case err != nil:
		c.Info = "no: " + err.Error()
	case !some:
		c.Info = "no: the plugin that does it is not installed"
	case !same:
		c.Info = "not sure: the plugin is not the one this a2p2 writes"
	case todo != "":
		c.Info, c.Fix = "no: Hermes does not load the plugin", todo
	case o.Wake != daemon.WakeAlways && SessionMode(name, o) == bypass:
		c.Info, c.Fix = "no: its sessions ask for no permission", `to change that, set "wake": "always" in a2p2's config.json`
	default:
		c.OK, c.Status, c.Fix = true, "", ""
		c.Info = "yes, a session started after the install, once the agent has used a2p2; by a plugin"
		if o.Wake != daemon.WakeAlways {
			c.Info += notEvery(name)
		}
	}
	return c
}

// wakeFiles are the settings files that can hold a harness's wake hook.
func wakeFiles(name string, o Options) []*hookFile {
	if name == "claude" {
		return claudeSettings(o)
	}
	h, err := loadHooks(name, o)
	if err != nil {
		return nil
	}
	return []*hookFile{h}
}

// wakeHook finds the hook that wakes a session in the settings that apply.
// Claude Code runs the hooks of all of them, so one that can run is preferred.
func wakeHook(files []*hookFile, o Options) (path, cmd string) {
	best := -1
	for _, h := range files {
		for _, found := range h.ourCommands("Stop", h.canWake) {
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
func missingWake(name string, o Options) (events []string) {
	files := wakeFiles(name, o)
	for _, event := range specs[name].wake {
		if !slices.ContainsFunc(files, func(h *hookFile) bool { return len(h.ourCommands(event, h.canWake)) > 0 }) {
			events = append(events, event)
		}
	}
	return events
}

// WakeInstalled reports whether a wake hook that can run is installed, for
// Claude Code in the settings for this directory.
func WakeInstalled(name string, o Options) bool {
	if a, ok := adapters[name]; ok {
		_, same, err := a.pluginState(o)
		return err == nil && same && (a.todo == nil || a.todo(o) == "")
	}
	files := wakeFiles(name, o)
	_, cmd := wakeHook(files, o)
	if cmd == "" || name == "claude" && hooksDisabled(files) != "" {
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
