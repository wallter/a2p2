// Whether an Antigravity (agy) session asks for permission. Its hooks are not
// told, so a2p2 reads the command line of agy and agy's own settings, and says
// "unknown" for anything it does not recognise.

package harness

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const agyParents = 4 // processes above a2p2 that are looked at

// agyPlain are the flags of an interactive agy that leave open what asks for
// permission (agy 1.6.3). With another flag or a subcommand, such as the shared
// server, the session's settings are not those of this process.
var agyPlain = []string{"-c", "--continue", "--conversation", "-r", "--resume", "-i", "--prompt-interactive", "--model", "--effort",
	"--agent", "--mode", "--add-dir", "--project", "--new-project", "--sandbox", "--no-server", "--log-file"}

// agyMode finds the agy above the process pid. line tells a process's parent
// and command line.
func agyMode(pid int, line func(int) (parent int, args string), o Options) string {
	for range agyParents {
		parent, args := line(pid)
		if f := strings.Fields(args); len(f) > 0 && filepath.Base(f[0]) == "agy" {
			return agyArgsMode(f[1:], o)
		}
		if pid = parent; pid <= 1 {
			break
		}
	}
	return unknown
}

func agyArgsMode(args []string, o Options) string {
	mode := agySettingsMode(o)
	for i, a := range args {
		flag, _, _ := strings.Cut(a, "=")
		switch {
		case flag == "--dangerously-skip-permissions":
			return bypass
		case a == "--mode=auto", a == "auto" && i > 0 && args[i-1] == "--mode": // what it asks for is not documented
			mode = unknown
		case i == 0 && !strings.HasPrefix(a, "-"), strings.HasPrefix(a, "-") && !slices.Contains(agyPlain, flag):
			mode = unknown
		}
	}
	return mode
}

// agySettingsMode reads toolPermission from agy's settings.json. Without it agy
// asks: its documentation names request-review as the default.
func agySettingsMode(o Options) string {
	home, err := o.home()
	if err != nil {
		return unknown
	}
	b, there, err := readMaybe(filepath.Join(home, ".gemini", "antigravity-cli", "settings.json"))
	if err != nil {
		return unknown
	}
	in := struct{ ToolPermission string }{}
	if there && json.Unmarshal(b, &in) != nil {
		return unknown
	}
	switch in.ToolPermission {
	case "", "request-review", "strict", "proceed-in-sandbox":
		return asks
	case "always-proceed":
		return bypass
	}
	return unknown
}

func processLine(pid int) (parent int, args string) {
	out, _ := exec.Command("ps", "-ww", "-o", "ppid=,args=", "-p", strconv.Itoa(pid)).Output()
	first, args, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	parent, _ = strconv.Atoi(first)
	return parent, args
}
