package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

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

func quote(s string) string {
	safe := s != ""
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("/._-+:@%=,", r)) {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	return `'` + strings.ReplaceAll(s, `'`, `'\''`) + `'`
}

func marker(name string) string { return " hook --harness " + name + " " }

func hookCmd(name, event string, o Options) string {
	return quote(o.Binary) + marker(name) + "--event " + event
}

func firstWord(cmd string) (word, rest string, ok bool) {
	var b strings.Builder
	i := 0
	for i < len(cmd) && cmd[i] != ' ' && cmd[i] != '\t' {
		switch c := cmd[i]; c {
		case '\'', '"':
			j := strings.IndexByte(cmd[i+1:], c)
			if j < 0 {
				return "", "", false
			}
			b.WriteString(cmd[i+1 : i+1+j])
			i += j + 2
		case '\\':
			if i+1 >= len(cmd) {
				return "", "", false
			}
			b.WriteByte(cmd[i+1])
			i += 2
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String(), cmd[i:], i > 0
}

func commands(entry json.RawMessage) []string {
	var e struct {
		Command string `json:"command"`
		Hooks   []struct {
			Command string `json:"command"`
		} `json:"hooks"`
	}
	if json.Unmarshal(entry, &e) != nil {
		return nil
	}
	cs := []string{}
	if e.Command != "" {
		cs = append(cs, e.Command)
	}
	for _, h := range e.Hooks {
		cs = append(cs, h.Command)
	}
	return cs
}

// isA2p2 reports whether a program is a file named a2p2.
func isA2p2(path string) bool { return strings.TrimSuffix(filepath.Base(path), ".exe") == "a2p2" }

func isOurs(name, cmd string) bool {
	cmd = strings.TrimPrefix(cmd, wakeExec)
	path, rest, ok := firstWord(cmd)
	if !ok || !isA2p2(path) {
		return false
	}
	for _, ev := range append(hookEvents(specs[name]), WakeEvent) {
		if rest == marker(name)+"--event "+ev {
			return true
		}
	}
	return false
}

// ourCommand is the command of a2p2's hook among the entries of an event, or "".
func ourCommand(name string, entries []json.RawMessage) (found string) {
	for _, e := range entries {
		for _, c := range commands(e) {
			if isOurs(name, c) {
				found = c
			}
		}
	}
	return found
}

func hookEvents(sp spec) []string {
	all := append([]string{sp.first}, sp.wake...)
	if sp.asks != "" {
		all = append(all, sp.asks)
	}
	return all
}

func mcpAdd(name string, o Options) []string {
	args := append([]string{"mcp", "add"}, specs[name].add...)
	args = append(args, "a2p2")
	if flag, home := specs[name].envFlag, otherHome(o); flag != "" && home != "" {
		args = append(args, flag, "A2P2_HOME="+home)
	}
	return append(args, "--", o.Binary, "mcp", "--harness", name)
}

func mcpRemove(name string) []string {
	return append(append([]string{"mcp", "remove"}, specs[name].remove...), "a2p2")
}

func quoteAll(words []string) string {
	q := make([]string, len(words))
	for i, w := range words {
		q[i] = quote(w)
	}
	return strings.Join(q, " ")
}
