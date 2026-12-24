package harness

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/daemon"
)

var Names = append(append([]string{}, hookNames...), "opencode", "hermes", "pi")

var hookNames = []string{"claude", "codex", "agy"}

type Options struct {
	HomeDir  string
	Binary   string
	DryRun   bool
	Run      func(name string, args ...string) error
	LookPath func(file string) (string, error)
	StateDir string
	Dir      string      // whose project settings apply (default: the current one)
	Wake     daemon.Wake // config.json's wake, for Doctor

	// Waiting is, for Doctor, the labels by harness for which a2p2 wait is open.
	Waiting map[string][]string
}

var goos = runtime.GOOS

var errHarnessWindows = errors.New("harnesses are not supported on Windows: a2p2 installs, uninstalls and checks none there")

type spec struct {
	cli     string
	file    []string
	wrapped bool
	nested  bool
	first   string
	named   bool     // events sit under a hook's name (agy.go)
	wake    []string // the events that start the wake hook
}

var specs = map[string]spec{
	"claude": {"claude", []string{".claude", "settings.json"}, true, true, "UserPromptSubmit", false,
		[]string{"Stop", "SessionStart", "StopFailure"}},
	"codex": {"codex", []string{".codex", "hooks.json"}, true, true, "UserPromptSubmit", false, []string{"Stop"}},
	"agy":   {"agy", []string{".gemini", "config", "hooks.json"}, false, false, "PreInvocation", true, nil},
}

func (o Options) lookPath(f string) (string, error) {
	if o.LookPath != nil {
		return o.LookPath(f)
	}
	return exec.LookPath(f)
}

func (o Options) run(name string, args ...string) error {
	if o.Run != nil {
		return o.Run(name, args...)
	}
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (o Options) home() (string, error) {
	if o.HomeDir != "" {
		return o.HomeDir, nil
	}
	return os.UserHomeDir()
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

func isOurs(name, cmd string) bool {
	cmd = strings.TrimPrefix(cmd, wakeExec)
	path, rest, ok := firstWord(cmd)
	if !ok || strings.TrimSuffix(filepath.Base(path), ".exe") != "a2p2" {
		return false
	}
	for _, ev := range append(hookEvents(specs[name]), WakeEvent) {
		if rest == marker(name)+"--event "+ev {
			return true
		}
	}
	return false
}

type events = map[string]json.RawMessage

type hookFile struct {
	path    string
	spec    spec
	existed bool
	orig    []byte
	doc     map[string]json.RawMessage
	evs     events
}

func loadHooks(name string, o Options) (*hookFile, error) {
	sp, ok := specs[name]
	if !ok {
		return nil, fmt.Errorf("unknown harness %q (want one of %s)", name, strings.Join(Names, ", "))
	}
	path, err := configFile(o, sp.file)
	if err != nil {
		return nil, err
	}
	return loadHookFile(path, sp)
}

func loadHookFile(path string, sp spec) (*hookFile, error) {
	h := &hookFile{path: path, spec: sp, doc: map[string]json.RawMessage{}}
	var err error
	h.orig, err = os.ReadFile(h.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		h.existed = true
		if len(bytes.TrimSpace(h.orig)) > 0 {
			if err := json.Unmarshal(h.orig, &h.doc); err != nil || h.doc == nil {
				return nil, fmt.Errorf("%s is not a valid JSON object (%v); fix or move it, a2p2 will not touch it", h.path, err)
			}
		}
	}
	h.evs = h.doc
	if sp.wrapped {
		h.evs = events{}
		if raw, ok := h.doc["hooks"]; ok {
			if err := json.Unmarshal(raw, &h.evs); err != nil || h.evs == nil {
				return nil, fmt.Errorf("%s: \"hooks\" is not an object; a2p2 will not touch it", h.path)
			}
		}
	}
	return h, nil
}

func (h *hookFile) array(event string) ([]json.RawMessage, error) {
	raw, ok := h.evs[event]
	if !ok {
		return nil, nil
	}
	var arr []json.RawMessage
	if err := json.Unmarshal(raw, &arr); err != nil {
		return nil, fmt.Errorf("%s: hooks.%s is not an array; a2p2 will not touch it", h.path, event)
	}
	return arr, nil
}

func (h *hookFile) set(name, event string, want bool, o Options) (bool, error) {
	arr, err := h.array(event)
	if err != nil {
		return false, err
	}
	cmd, entry := h.entry(name, event, o)
	var keep []json.RawMessage
	changed, current := false, false
	for _, e := range arr {
		cs := commands(e)
		ours, other := 0, 0
		for _, c := range cs {
			if isOurs(name, c) {
				ours++
			} else {
				other++
			}
		}
		switch {
		case ours == 0:
			keep = append(keep, e)
		case want && !current && ours == 1 && other == 0 && cs[0] == cmd && (!slices.Contains(h.spec.wake, event) || slices.ContainsFunc(claudeHooks(e), h.canWake)):
			current = true
			keep = append(keep, e)
		case other == 0:
			changed = true
		default:
			var m map[string]json.RawMessage
			var inner []json.RawMessage
			if json.Unmarshal(e, &m) != nil || json.Unmarshal(m["hooks"], &inner) != nil {
				keep = append(keep, e)
				continue
			}
			var rest []json.RawMessage
			for _, ih := range inner {
				if cs := commands(ih); len(cs) == 0 || !isOurs(name, cs[0]) {
					rest = append(rest, ih)
				}
			}
			m["hooks"], _ = json.Marshal(rest)
			ne, _ := json.Marshal(m)
			keep = append(keep, ne)
			changed = true
		}
	}
	if want && !current {
		b, _ := json.Marshal(entry)
		keep = append(keep, b)
		changed = true
	}
	if !changed {
		return false, nil
	}
	if len(keep) == 0 {
		delete(h.evs, event)
	} else {
		h.evs[event], _ = json.Marshal(keep)
	}
	return true, nil
}

func (h *hookFile) encode() ([]byte, error) {
	if h.spec.wrapped {
		if len(h.evs) == 0 {
			delete(h.doc, "hooks")
		} else {
			h.doc["hooks"], _ = json.Marshal(h.evs)
		}
	}
	b, err := core.MarshalJSONIndentNoEscape(h.doc)
	if err != nil {
		return nil, err
	}
	return keepLayout(h.orig, b), nil
}

const (
	bakSuffix = ".a2p2.bak"
	newSuffix = ".a2p2.new"
)

func (h *hookFile) realPath() string {
	if r, err := filepath.EvalSymlinks(h.path); err == nil {
		return r
	}
	return h.path
}

func (h *hookFile) write(record bool) error {
	b, err := h.encode()
	if err != nil {
		return err
	}
	if err := saveRecorded(h.realPath(), h.existed, h.orig, b, record); err != nil {
		return err
	}
	h.orig, h.existed = b, true
	return nil
}

// hookEvents are the events a2p2 has ever used, for uninstall too: Stop had
// another hook once (D112).
func hookEvents(sp spec) []string {
	if len(sp.wake) > 0 {
		return append([]string{sp.first}, sp.wake...)
	}
	return []string{sp.first, "Stop"}
}

func mcpAdd(name string, o Options) []string {
	switch name {
	case "claude":
		return []string{"mcp", "add", "--transport", "stdio", "--scope", "user", "a2p2", "--", o.Binary, "mcp", "--harness", name}
	default:
		return []string{"mcp", "add", "a2p2", "--", o.Binary, "mcp", "--harness", name}
	}
}

func mcpRemove(name string) []string {
	if name == "claude" {
		return []string{"mcp", "remove", "--scope", "user", "a2p2"}
	}
	return []string{"mcp", "remove", "a2p2"}
}

func prefix(o Options) string {
	if o.DryRun {
		return "would "
	}
	return ""
}

func Install(name string, o Options) (string, error) {
	if goos == "windows" {
		return "", errHarnessWindows
	}
	warn, err := checkBinary(o)
	if err != nil {
		return "", err
	}
	var rep string
	if a, ok := adapters[name]; ok {
		var old string
		if name == "pi" {
			if old, err = dropPiSkill(o); err != nil {
				return "", err
			}
		}
		rep, err = a.install(name, o)
		if old != "" && err == nil {
			rep += "\n" + old
		}
	} else {
		rep, err = installHooked(name, o)
	}
	if warn != "" {
		rep = strings.TrimPrefix(rep+"\n"+warn, "\n")
	}
	return rep, err
}

func installHooked(name string, o Options) (string, error) {
	h, err := loadHooks(name, o)
	if err != nil {
		return "", err
	}
	// isOurs tells our hooks by this file name; under another one, doctor
	// and uninstall could not tell them from the user's own.
	if base := filepath.Base(o.Binary); strings.TrimSuffix(base, ".exe") != "a2p2" {
		return "", fmt.Errorf("this program is %s, and %s hooks must run a file named a2p2: copy it to a file named a2p2 "+
			"(a link to it is not enough), then run: a2p2 install %s", o.Binary, name, name)
	}
	cli := h.spec.cli
	if _, err := o.lookPath(cli); err != nil {
		return "", fmt.Errorf("%s is not on PATH; install it first, then run: a2p2 install %s", cli, name)
	}
	if _, err := resolve(h.path); err != nil {
		return "", err
	}
	// A hook file a2p2 will not edit is refused before anything changes.
	if _, err := h.place(name, h.spec.first, true, o); err != nil {
		return "", err
	}
	if path, _ := codexConfig(o); name == "codex" {
		if _, err := resolve(path); err != nil {
			return "", err
		}
	}
	p := prefix(o)
	rep := []string{fmt.Sprintf("%sregister MCP server: %s mcp add a2p2 (%s)", p, cli, o.Binary)}
	if o.DryRun {
		rep = []string{"would run: " + cli + " " + quoteAll(mcpAdd(name, o))}
	}

	rec, err := loadRecord(name, o)
	if err != nil {
		return "", err
	}
	if rec == nil {
		file, had, prior, err := cliEntry(name, o)
		if err != nil {
			return "", err
		}
		rec = &record{Harness: name, File: file, Had: had, Prior: prior}
		if had {
			rep = append(rep, p+"replace the entry named a2p2 already in "+file+"; uninstall puts it back")
		}
		if !o.DryRun {
			if err := saveRecord(rec, o); err != nil {
				return "", err
			}
		}
	}
	if !o.DryRun {
		_ = o.run(cli, mcpRemove(name)...)
		if err := o.run(cli, mcpAdd(name, o)...); err != nil {
			return strings.Join(rep, "\n"), fmt.Errorf("%s mcp add failed: %w", cli, err)
		}
	}
	if name == "codex" {
		path, _ := codexConfig(o)
		rep = append(rep, fmt.Sprintf(codexByHand, path))
	}
	if h, err = loadHooks(name, o); err != nil {
		return strings.Join(rep, "\n"), err
	}

	c, err := h.place(name, h.spec.first, true, o)
	if err != nil {
		return strings.Join(rep, "\n"), err
	}
	var changed []string
	if c {
		changed = append(changed, h.spec.first)
	}
	// A value that is not an array is left alone.
	old := false
	for _, event := range hookEvents(h.spec)[1:] {
		wakes := slices.Contains(h.spec.wake, event)
		c, err := h.place(name, event, wakes, o)
		switch {
		case err != nil && wakes:
			rep = append(rep, err.Error()+", so mail does not wake an idle session")
		case err != nil || !c:
		case wakes:
			changed = append(changed, event)
		default:
			old = true
		}
	}
	existed := h.existed
	if len(changed) == 0 && !old {
		rep = append(rep, fmt.Sprintf("hooks already up to date in %s", h.path))
	} else {
		if !o.DryRun {
			if err := h.write(true); err != nil {
				return strings.Join(rep, "\n"), err
			}
		}
		if len(changed) > 0 {
			rep = append(rep, fmt.Sprintf("%supdate hook(s) %s in %s", p, strings.Join(changed, ", "), h.path))
			if o.DryRun {
				rep = append(rep, h.preview(name, changed, o)...)
			}
		}
		if old {
			rep = append(rep, fmt.Sprintf("%sremove the Stop hook an earlier a2p2 added to %s", p, h.path))
		}
		if existed {
			rep = append(rep, "the file as it was before a2p2 first changed it is kept at "+h.path+bakSuffix+
				" until uninstall restores it")
		}
	}
	if warn := h.rejection(); warn != "" {
		rep = append(rep, warn+"; "+rejectionFix)
	}
	if name == "codex" {
		rep = append(rep, "Codex runs a new or changed hook only after you approve it: open Codex and type /hooks. Until then mail wakes no idle session")
	}
	if name == "claude" {
		rep = append(rep, "Running multiple Claude Code sessions in one directory? Set a distinct A2P2_NAME in each session's environment so mailboxes and hooks stay separate.")
	}
	return strings.Join(rep, "\n"), nil
}

func Uninstall(name string, o Options) (string, error) {
	if goos == "windows" {
		return "", errHarnessWindows
	}
	if a, ok := adapters[name]; ok {
		return a.uninstall(name, o)
	}
	h, err := loadHooks(name, o)
	if err != nil {
		return "", err
	}
	rec, err := loadRecord(name, o)
	if err != nil {
		return "", err
	}
	if rec == nil {
		return noRecord(name, o), nil
	}
	if _, err := resolve(h.path); err != nil {
		return "", err
	}
	expected, err := configFile(o, mcpFiles[name])
	if err != nil {
		return "", err
	}
	if err := rec.check(expected, o); err != nil {
		return "", err
	}

	p := prefix(o)
	var changed []string
	for _, ev := range hookEvents(h.spec) {
		c, err := h.place(name, ev, false, o)
		if err != nil {
			return "", err
		}
		if c {
			changed = append(changed, ev)
		}
	}
	var rep []string
	if len(changed) == 0 {
		rep = append(rep, "no a2p2 hooks found in "+h.path)
	} else {
		if !o.DryRun {
			if err := h.write(false); err != nil {
				return "", err
			}
		}
		rep = append(rep, fmt.Sprintf("%sremove hook(s) %s from %s", p, strings.Join(changed, ", "), h.path))
	}
	more, err := h.restore(o.DryRun)
	if err != nil {
		return "", err
	}
	rep = append(rep, more...)
	cli := h.spec.cli
	var mcp []string
	if _, err := o.lookPath(cli); err != nil {
		mcp = append(mcp, cli+" is not on PATH; skipped mcp remove. The install record is kept: run uninstall again once "+cli+" is back")
		return strings.Join(append(rep, mcp...), "\n"), nil
	}
	remove := cli + " " + strings.Join(mcpRemove(name), " ")
	mcp = append(mcp, p+"unregister MCP server: "+remove)
	if !o.DryRun {
		if err := o.run(cli, mcpRemove(name)...); err != nil {
			mcp = append(mcp, "mcp remove reported: "+err.Error())

			still, _, rerr := registered(name, o)
			switch {
			case still:
				mcp = append(mcp, "the a2p2 MCP server is still registered with "+name+
					". The install record is kept: run uninstall again once "+remove+" works")
				return strings.Join(append(rep, mcp...), "\n"), nil
			case rerr != nil:
				return strings.Join(append(rep, mcp...), "\n"), fmt.Errorf("could not read whether a2p2 is still registered with %s (%w); "+
					"the install record is kept: run uninstall again", name, rerr)
			}
		}
	}
	if rec.Had {
		mcp = append(mcp, p+"put back the entry named a2p2 that install replaced, in "+rec.File)
		if !o.DryRun {
			if err := putBackCLIEntry(name, rec); err != nil {
				return strings.Join(append(rep, mcp...), "\n"), err
			}
		}
	}
	if !o.DryRun {
		if err := dropRecord(name, o); err != nil {
			return strings.Join(append(rep, mcp...), "\n"), err
		}
	}
	return strings.Join(append(rep, mcp...), "\n"), nil
}

func (h *hookFile) restore(dry bool) ([]string, error) {
	cur, err := h.encode()
	if err != nil {
		return nil, err
	}
	return restoreRecorded(h.realPath(), cur, h.orig, h.existed, len(h.doc) == 0, same, dry)
}

func prefixed(dry bool, s string) string {
	if dry {
		return "would " + s
	}
	return s
}

func same(a, b []byte) bool {
	orEmpty := func(b []byte) []byte {
		if len(bytes.TrimSpace(b)) == 0 {
			return []byte("{}")
		}
		return b
	}
	return sameJSON(orEmpty(a), orEmpty(b))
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
		if _, err := o.lookPath(specs[name].cli); err != nil {
			if c := missingCLI(name, specs[name].cli, o); c != nil {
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
			found, problem, fix = h.namedHook(name)
		} else if err == nil {
			var arr []json.RawMessage
			if arr, err = h.array(h.spec.first); err == nil {
				for _, e := range arr {
					for _, cmd := range commands(e) {
						if isOurs(name, cmd) {
							found = cmd
						}
					}
				}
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

			hook.OK, hook.Info, hook.Fix, hook.NotConnected = true, "not connected (to connect: a2p2 install "+name+")", "", true
			reg.OK, reg.Info, reg.Fix, reg.NotConnected = true, "not connected", "", true
			out = append(out, hook, reg)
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
