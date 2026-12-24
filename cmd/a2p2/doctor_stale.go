// doctor's look for a2p2 processes started before this binary was installed:
// an MCP server keeps the old build until its next tool call, a wait until it is
// started again.
// Windows has no ps, so nothing is listed there.
package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/harness"
)

var listProcesses = func(ctx context.Context) ([]byte, error) {
	if runtime.GOOS == "windows" {
		return nil, nil
	}
	return exec.CommandContext(ctx, "ps", "-axww", "-o", "pid=,etime=,command=").Output()
}

// longRunning are the commands that stay: what each is and what to do about an
// old one. %s takes the process IDs.
var longRunning = []struct{ command, what, fix string }{
	{"mcp", "MCP server", "nothing: its next tool call takes the installed version. If calls are refused, reconnect the a2p2 MCP server in that session"},
	{"wait", "a2p2 wait", "stop it (kill %s) and run the wait again"},
	{"hook", "wake hook", "it ends with its session; start a new one, or kill %s"},
}

// Those that work in another home than home are not this one's to stop.
func staleChecks(ctx context.Context, binary, home string, now time.Time) []harness.Check {
	installed, err := os.Stat(binary)
	if err != nil {
		return nil
	}
	out, err := listProcesses(ctx)
	if err != nil {
		return []harness.Check{{Name: "running a2p2", Status: harness.StatusNotChecked, Info: "cannot list processes: " + err.Error()}}
	}
	old, unsure := map[string][]string{}, map[string]string{}
	for line := range strings.Lines(string(out)) {
		f := strings.Fields(line)
		if len(f) < 4 || !runsOlder(f[0], f[2], binary, installed) {
			continue
		}
		age, err := elapsed(f[1])
		if err != nil || !now.Add(-age+2*time.Second).Before(installed.ModTime()) {
			continue
		}
		if theirs, known := homeOf(f[0]); !known {
			unsure[f[3]] = " (maybe of another A2P2_HOME)"
		} else if filepath.Clean(theirs) != filepath.Clean(home) {
			continue
		}
		old[f[3]] = append(old[f[3]], f[0])
	}
	var checks []harness.Check
	for _, k := range longRunning {
		if pids := old[k.command]; len(pids) > 0 {
			fix := k.fix
			if strings.Contains(fix, "%s") {
				fix = fmt.Sprintf(fix, strings.Join(pids, " "))
			}
			checks = append(checks, harness.Check{Name: "old " + k.what, OK: true, Fix: fix,
				Info: fmt.Sprintf("warning: pid %s started before this a2p2 was installed", strings.Join(pids, ", ")) + unsure[k.command]})
		}
	}
	return checks
}

// homeOf is the a2p2 home a process works in, where the system tells (Linux).
var homeOf = func(pid string) (string, bool) {
	env, err := os.ReadFile("/proc/" + pid + "/environ")
	if err != nil {
		return "", false
	}
	vars := map[string]string{}
	for kv := range strings.SplitSeq(string(env), "\x00") {
		k, v, _ := strings.Cut(kv, "=")
		vars[k] = v
	}
	if h := vars["A2P2_HOME"]; h != "" {
		return h, true
	}
	return filepath.Join(vars["HOME"], ".a2p2"), vars["HOME"] != ""
}

// executableOf is the file a process runs, where the system tells (Linux). It
// ends in deletedMark if another file has taken its place.
var executableOf = func(pid string) (string, error) {
	return os.Readlink("/proc/" + pid + "/exe")
}

const deletedMark = " (deleted)"

// runsOlder reports whether a process that started before this binary was
// installed runs one that stood in its place. An MCP server or a wait may have
// gone over to this one since.
func runsOlder(pid, argv0, binary string, installed os.FileInfo) bool {
	if path, err := executableOf(pid); err == nil {
		return path == binary+deletedMark
	}
	if argv0 == "a2p2" {
		return filepath.Base(binary) == "a2p2"
	}
	it, err := os.Stat(argv0)
	return err == nil && filepath.IsAbs(argv0) && os.SameFile(it, installed)
}

// elapsed reads ps's etime, [[days-]hours:]minutes:seconds.
func elapsed(s string) (time.Duration, error) {
	days, clock, found := strings.Cut(s, "-")
	if !found {
		days, clock = "0", s
	}
	d, err := strconv.Atoi(days)
	total := 0
	for part := range strings.SplitSeq(clock, ":") {
		n, partErr := strconv.Atoi(part)
		if partErr != nil {
			return 0, partErr
		}
		total = total*60 + n
	}
	return time.Duration(d)*24*time.Hour + time.Duration(total)*time.Second, err
}
