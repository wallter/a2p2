package harness

import (
	"encoding/json"
	"errors"
	"strings"
)

func (a fileAdapter) doctor(name string, o Options) Check {
	c := Check{Name: name + " " + a.what, Fix: "a2p2 install " + name}
	found, command, err := a.find(o)
	if !found && err == nil {
		c.OK, c.Info, c.Fix, c.NotConnected = true, "not connected (to connect: a2p2 install "+name+")", "", true
	} else {
		c.checkLaunch(command, o.Binary, err, a.what+" in place for "+name)
	}
	return c
}

func (c *Check) checkLaunch(command, binary string, err error, success string) {
	switch {
	case errors.Is(err, errDisabled):
		c.Info, c.Fix = err.Error(), "Enable the server in the harness if you want to use it."
	case errors.Is(err, errMCPArgs), errors.Is(err, errOtherHome):
		c.Info = err.Error()
	case err != nil:
		c.Info = "cannot read the configuration: " + err.Error()
	case strings.TrimSpace(command) == "":
		c.Info = "the a2p2 entry has no usable command"
	case command != binary:
		c.Info = "the entry points at a different a2p2 binary: " + command
	default:
		c.OK, c.Info, c.Fix = true, success, ""
	}
}

type Check struct {
	Name string `json:"name"`
	OK   bool   `json:"ok"`
	Info string `json:"info"`
	Fix  string `json:"fix,omitempty"`

	// Status is StatusNo or StatusNotChecked for a line that is neither
	// passed nor failed; OK is false then.
	Status string `json:"status,omitempty"`

	NotConnected bool `json:"-"`
}

func AnyConnected(checks []Check) bool {
	for _, c := range checks {
		if !c.NotConnected {
			return true
		}
	}
	return false
}

func missingCLI(name, cli string, o Options) *Check {
	rec, err := loadRecord(name, o)
	if rec != nil && err == nil {
		return notChecked(name, cli)
	}
	return nil
}

func Doctor(o Options) []Check {
	if goos == "windows" {
		return []Check{{Name: "harnesses", OK: true, Info: "harnesses are not supported on Windows: a2p2 installs, uninstalls and checks none there"}}
	}
	var out []Check
	for _, name := range hookNames {
		if _, err := o.lookPath(specs[name].name); err != nil {
			if c := missingCLI(name, specs[name].name, o); c != nil {
				out = append(out, *c)
			}
			continue
		}
		o := o
		hook := Check{Name: name + " hook", Fix: "a2p2 install " + name}
		reg := Check{Name: name + " MCP server", Fix: "a2p2 install " + name}
		var found, problem, fix string
		h, err := loadHooks(name, o)
		if err == nil && h.spec.named {
			found, problem, fix = h.namedHook()
		} else if err == nil {
			var arr []json.RawMessage
			if arr, err = h.array(h.spec.first); err == nil {
				found = ourCommand(name, arr)
			}
		}
		where, project := "", ""
		if h != nil {
			where = h.path
		}
		if name == "claude" && err == nil && found == "" {
			if where, project = projectHook(o, h.path); project == "" {
				where = h.path
			}
		}
		isReg, command, regErr := registered(name, o)
		if err == nil && regErr == nil && found == "" && project == "" && !isReg {

			// One line for a harness that is not connected.
			out = append(out, Check{Name: name, OK: true, NotConnected: true, Info: "not connected (to connect: a2p2 install " + name + ")"})
			continue
		}
		switch want := hookCmd(name, specs[name].first, o); {
		case err != nil:
			hook.Info = err.Error()
		case project != "":
			if prog, _, same := program(project, o); !same {
				hook.Info, hook.Fix = "hook in "+where+" points at a different a2p2 binary: "+prog, "correct that path"
				break
			}
			hook.OK, hook.Info, hook.Fix = true, "unread-notice hook in "+where, ""
		case found == "":
			hook.Info = "the unread-notice hook is missing from " + h.path + " although the MCP server is registered"
		case problem != "":
			hook.Info, hook.Fix = problem, fix
		case found != want:
			hook.Info = "hook in " + h.path + " points at a different a2p2 binary: " + found
		default:
			hook.OK, hook.Info, hook.Fix = true, "unread-notice hook installed in "+h.path, ""
			if len(specs[name].wake) > 0 {
				if missing := missingWake(name, o); len(missing) == 0 {
					hook.Info += ", and the hook that wakes an idle session on mail"
				} else {
					hook.OK, hook.Fix = false, "a2p2 install "+name
					hook.Info = "the hook that wakes an idle session on mail is missing for " + strings.Join(missing, ", ") + " from " + h.path
				}
			}
			if hook.OK && specs[name].asks != "" {
				if canAsk(name, o) {
					hook.Info += ", and the one that lets you answer permission prompts from elsewhere"
				} else {
					hook.OK, hook.Fix = false, "a2p2 install "+name
					hook.Info = "the hook that lets you answer permission prompts from elsewhere is missing from " + h.path
				}
			}
			if name == "codex" {

				hook.Info += "; approve both in /hooks (Codex runs them only then; doctor cannot check that)"
			}
		}
		if !isReg && regErr == nil {
			reg.Info = "the a2p2 MCP server is not registered with " + name + " although its hook is installed"
		} else {
			reg.checkLaunch(command, o.Binary, regErr, "MCP server registered with "+name)
		}
		out = append(out, hook, reg, wakeCheck(name, o))
	}
	for _, name := range Names[len(hookNames):] {
		if a := adapters[name]; a.cli != "" {
			if _, err := o.lookPath(a.cli); err == nil {
				c := a.doctor(name, o)
				if out = append(out, c); !c.NotConnected {
					out = append(out, wakeCheck(name, o))
				}
			} else if c := missingCLI(name, a.cli, o); c != nil {
				out = append(out, *c)
			}
		}
	}
	if AnyConnected(out) {
		if c, ok := binaryCheck(o); ok {
			out = append(out, c)
		}
	}
	return out
}

func notChecked(name, cli string) *Check {
	return &Check{Name: name, Status: StatusNotChecked,
		Info: "not checked: installed by a2p2, but " + cli + " is not on PATH", Fix: "run a2p2 doctor where " + cli + " is on PATH"}
}
