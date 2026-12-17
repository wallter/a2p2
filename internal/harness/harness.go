// Package harness knows how to plug a2p2 into each agent harness: registering
// the MCP server, installing the unread-notice hook, and undoing both.
//
// MCP registration goes through each harness's own CLI (their config formats
// are theirs to own). The hook JSON files are edited here, preserving every
// key we do not own.
package harness

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
)

// Names lists supported harnesses: first those registered through their own
// CLI with an unread-notice hook (hookNames), then those whose one
// configuration file a2p2 edits itself (adapters, in config.go).
var Names = append(append([]string{}, hookNames...), "opencode", "hermes", "pi")

var hookNames = []string{"claude", "codex", "agy"}

// Options control install/uninstall. Paths default to the real config
// locations; tests override HomeDir, Run and LookPath.
type Options struct {
	HomeDir  string                                  // user's home directory ("" = os.UserHomeDir)
	Binary   string                                  // absolute path of the a2p2 binary to register
	DryRun   bool                                    // describe changes without writing or running anything
	Run      func(name string, args ...string) error // runs a harness CLI (nil = exec)
	LookPath func(file string) (string, error)       // nil = exec.LookPath
	StateDir string                                  // where install records live ("" = $A2P2_HOME/installs or ~/.a2p2/installs)
}

// goos is the system install, uninstall and doctor act for. A var so the
// tests of the Windows refusals can set it; nothing else changes it.
var goos = runtime.GOOS

// errHarnessWindows is all a2p2 says about harnesses on Windows, where
// none are set up, checked or removed (D112, D114): a2p2 itself runs
// there, but no harness has ever been installed by it.
var errHarnessWindows = errors.New("harnesses are not supported on Windows: a2p2 installs, uninstalls and checks none there")

type spec struct {
	cli     string
	file    []string // path under home
	wrapped bool     // events live under a top-level "hooks" key
	nested  bool     // entry is {"hooks":[{command}]} rather than the command itself
	first   string   // turn-start event
}

var specs = map[string]spec{
	"claude": {"claude", []string{".claude", "settings.json"}, true, true, "UserPromptSubmit"},
	"codex":  {"codex", []string{".codex", "hooks.json"}, true, true, "UserPromptSubmit"},
	// agy: top-level event names. The PreInvocation event name is UNVERIFIED.
	"agy": {"agy", []string{".gemini", "config", "hooks.json"}, false, false, "PreInvocation"},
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

// quote makes s safe as one shell word: bare if it only has safe characters,
// otherwise single-quoted with embedded quotes written as '\”.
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

// firstWord splits a leading shell word (bare, single-quoted, backslash
// escaped, or the double-quoted form older installs wrote) from cmd.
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

// commands lists the command strings inside one event entry.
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

// isOurs reports whether cmd is exactly "<path to a2p2> hook --harness <name>
// --event <Event>" for some binary path; anything else is the user's.
func isOurs(name, cmd string) bool {
	path, rest, ok := firstWord(cmd)
	if !ok || strings.TrimSuffix(filepath.Base(path), ".exe") != "a2p2" {
		return false
	}
	for _, ev := range hookEvents(specs[name]) {
		if rest == marker(name)+"--event "+ev {
			return true
		}
	}
	return false
}

type events = map[string]json.RawMessage

// hookFile is a parsed hook JSON file.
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
	h := &hookFile{path: path, spec: sp, doc: map[string]json.RawMessage{}}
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

// set makes the event contain exactly one current a2p2 entry (want) or none.
// It reports whether anything changed.
func (h *hookFile) set(name, event string, want bool, o Options) (bool, error) {
	arr, err := h.array(event)
	if err != nil {
		return false, err
	}
	cmd := hookCmd(name, event, o)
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
		case want && !current && ours == 1 && other == 0 && cs[0] == cmd:
			current = true
			keep = append(keep, e)
		case other == 0:
			changed = true // stale or duplicate entry of ours: drop
		default: // ours mixed with foreign commands in one entry: strip only ours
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
		cmdObj := map[string]any{"type": "command", "command": cmd, "timeout": 5}
		var entry any = cmdObj
		if h.spec.nested {
			entry = map[string]any{"hooks": []any{cmdObj}}
		}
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
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	err := enc.Encode(h.doc)
	return buf.Bytes(), err
}

// Before a2p2 first changes a hook file it records what was there, beside
// the file, so that Uninstall can put the home back as it was (I2):
//
//   - <file>.a2p2.bak is the file as it was before a2p2 first touched it.
//     Uninstall removes a2p2's entries, writes these exact bytes back when
//     nothing else changed since, and deletes the backup.
//   - <file>.a2p2.new says a2p2 created the file, and lists the directories
//     it created for it. Uninstall deletes the file if nothing but a2p2's
//     entries were in it, then those directories if they are empty, then
//     the marker.
const (
	bakSuffix = ".a2p2.bak"
	newSuffix = ".a2p2.new"
)

// realPath resolves a symlinked hook file so the link survives.
func (h *hookFile) realPath() string {
	if r, err := filepath.EvalSymlinks(h.path); err == nil {
		return r
	}
	return h.path
}

// write saves atomically, recording the original first (see bakSuffix),
// and only while the file still holds what loadHooks read (see
// writeGuarded). Existing permission bits are kept.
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

// hookEvents lists the events a2p2 recognises as its own: the turn-start
// one install writes, and Stop, which earlier versions wrote as an opt-in
// end-of-turn hook (D112 removed it). isOurs still claims a Stop entry,
// and uninstall still removes one an earlier install left.
func hookEvents(sp spec) []string { return []string{sp.first, "Stop"} }

func mcpAdd(name string, o Options) []string {
	switch name {
	case "claude":
		return []string{"mcp", "add", "--transport", "stdio", "--scope", "user", "a2p2", "--", o.Binary, "mcp", "--harness", name}
	default:
		return []string{"mcp", "add", "a2p2", "--", o.Binary, "mcp", "--harness", name}
	}
}

func prefix(o Options) string {
	if o.DryRun {
		return "would "
	}
	return ""
}

// Install registers a2p2 with a harness and returns a human-readable report.
// The CLI runs first; the hook file is read and rewritten as late as
// possible. On Windows it is not supported and says so before anything
// else runs (D112, D114).
func Install(name string, o Options) (string, error) {
	if goos == "windows" {
		return "", errHarnessWindows
	}
	warn, err := checkBinary(o) // binary.go
	if err != nil {
		return "", err
	}
	var rep string
	if a, ok := adapters[name]; ok {
		rep, err = a.install(name, o)
	} else {
		rep, err = installHooked(name, o)
	}
	if warn != "" {
		rep = strings.TrimPrefix(rep+"\n"+warn, "\n")
	}
	return rep, err
}

// installHooked installs into a harness registered through its own CLI.
func installHooked(name string, o Options) (string, error) {
	h, err := loadHooks(name, o) // validate early; re-read below
	if err != nil {
		return "", err
	}
	cli := h.spec.cli
	if _, err := o.lookPath(cli); err != nil {
		return "", fmt.Errorf("%s is not on PATH; install it first, then run: a2p2 install %s", cli, name)
	}
	if _, err := resolve(h.path); err != nil {
		return "", err
	}
	if path, _ := codexConfig(o); name == "codex" {
		if _, err := resolve(path); err != nil {
			return "", err
		}
	}
	p := prefix(o)
	rep := []string{fmt.Sprintf("%sregister MCP server: %s mcp add a2p2 (%s)", p, cli, o.Binary)}
	// The first install records what it replaces, before changing anything.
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
		_ = o.run(cli, "mcp", "remove", "a2p2") // idempotent: ignore failure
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
	// Only the turn-start hook is installed (D112): a Stop hook an
	// earlier version wrote is still removed by uninstall.
	c, err := h.set(name, h.spec.first, true, o)
	if err != nil {
		return strings.Join(rep, "\n"), err
	}
	var changed []string
	if c {
		changed = append(changed, h.spec.first)
	}
	existed := h.existed // before write: only a file that was there is kept
	if len(changed) == 0 {
		rep = append(rep, fmt.Sprintf("hooks already up to date in %s", h.path))
	} else {
		if !o.DryRun {
			if err := h.write(true); err != nil {
				return strings.Join(rep, "\n"), err
			}
		}
		rep = append(rep, fmt.Sprintf("%supdate hook(s) %s in %s", p, strings.Join(changed, ", "), h.path))
		if existed {
			rep = append(rep, "the file as it was before a2p2 first changed it is kept at "+h.path+bakSuffix+
				" until uninstall restores it")
		}
	}
	if name == "codex" {
		rep = append(rep, "Codex requires trusting new hooks: open the Codex TUI and approve them with /hooks")
	}
	return strings.Join(rep, "\n"), nil
}

// Uninstall removes exactly what Install added, and the records Install
// kept to undo it, so the home is as it was (I2). On Windows it is not
// supported and says so before anything else runs (D112, D114): no
// harness has ever been installed by a2p2 there.
func Uninstall(name string, o Options) (string, error) {
	if goos == "windows" {
		return "", errHarnessWindows
	}
	if a, ok := adapters[name]; ok {
		return a.uninstall(name, o)
	}
	h, err := loadHooks(name, o) // validate before touching anything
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
	// The reverse of Install: the hook file first, then the registration.
	p := prefix(o)
	var changed []string
	for _, ev := range hookEvents(h.spec) {
		c, err := h.set(name, ev, false, o)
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
	mcp = append(mcp, p+"unregister MCP server: "+cli+" mcp remove a2p2")
	if !o.DryRun {
		if err := o.run(cli, "mcp", "remove", "a2p2"); err != nil {
			mcp = append(mcp, "mcp remove reported: "+err.Error())
			// The CLI also fails when nothing is registered. Unless the
			// entry is seen to be gone, keep the record so uninstall can
			// run again (I2), as when the CLI is not on PATH.
			still, _, rerr := registered(name, o)
			switch {
			case still:
				mcp = append(mcp, "the a2p2 MCP server is still registered with "+name+
					". The install record is kept: run uninstall again once "+cli+" mcp remove a2p2 works")
				return strings.Join(append(rep, mcp...), "\n"), nil
			case rerr != nil:
				return strings.Join(append(rep, mcp...), "\n"), fmt.Errorf("could not read whether a2p2 is still registered with %s (%w); "+
					"the install record is kept: run uninstall again", name, rerr)
			}
		}
	}
	if rec.Had {
		expected, err := configFile(o, mcpFiles[name])
		if err != nil {
			return strings.Join(append(rep, mcp...), "\n"), err
		}
		if filepath.Clean(rec.File) != filepath.Clean(expected) {
			mcp = append(mcp, "left "+rec.File+" alone (expected "+expected+"); put back the prior entry yourself if needed")
		} else {
			mcp = append(mcp, p+"put back the entry named a2p2 that install replaced, in "+rec.File)
			if !o.DryRun {
				if err := putBackCLIEntry(name, rec); err != nil {
					return strings.Join(append(rep, mcp...), "\n"), err
				}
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

// restore finishes an uninstall of the hook file once a2p2's entries are
// gone (see bakSuffix and restoreRecorded). It returns lines for the report.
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

// same reports whether two hook files hold the same JSON value; an empty
// file counts as an empty object.
func same(a, b []byte) bool {
	var x, y any
	parse := func(b []byte, v *any) bool {
		if len(bytes.TrimSpace(b)) == 0 {
			*v = map[string]any{}
			return true
		}
		return json.Unmarshal(b, v) == nil
	}
	return parse(a, &x) && parse(b, &y) && reflect.DeepEqual(x, y)
}

// Check is one doctor finding.
type Check struct {
	Name string `json:"name"`
	OK   bool   `json:"ok"`
	Info string `json:"info"`
	Fix  string `json:"fix,omitempty"`

	// NotConnected marks a harness that is present but not set up by a2p2,
	// which is a choice and not a fault. It is not part of the JSON output.
	NotConnected bool `json:"-"`
}

// AnyConnected reports whether any of the checks belongs to a harness that
// is connected, fully or partly. With no checks at all (no harness command
// on the PATH) it is false.
func AnyConnected(checks []Check) bool {
	for _, c := range checks {
		if !c.NotConnected {
			return true
		}
	}
	return false
}

// missingCLI says of a harness whose program is not on PATH that a2p2
// installed into it, so a person can tell it was skipped: one Check when
// there is an install record, and nil otherwise.
func missingCLI(name, cli string, o Options) *Check {
	rec, err := loadRecord(name, o)
	if rec != nil && err == nil {
		return &Check{Name: name, OK: true, Info: "installed by a2p2, but " + cli + " is not on PATH, so it was not checked"}
	}
	return nil
}

// Doctor reports whether each installed harness is wired correctly: its
// unread-notice hook and its MCP registration, each by name, so a half
// install says which half is missing, and for Codex which a2p2 tools run
// without a prompt. It never runs a model or a harness. On Windows there
// is nothing to report: one line says harnesses are not supported there
// and no harness check is listed (D112, D114).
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
		var found string
		h, err := loadHooks(name, o)
		if err == nil {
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
		isReg, command, regErr := registered(name, o)
		if err == nil && regErr == nil && found == "" && !isReg {
			// Not connecting a harness is a choice, not a fault.
			hook.OK, hook.Info, hook.Fix, hook.NotConnected = true, "not connected (to connect: a2p2 install "+name+")", "", true
			reg.OK, reg.Info, reg.Fix, reg.NotConnected = true, "not connected", "", true
			out = append(out, hook, reg)
			continue
		}
		switch want := hookCmd(name, specs[name].first, o); {
		case err != nil:
			hook.Info = err.Error()
		case found == "":
			hook.Info = "the unread-notice hook is missing from " + h.path + " although the MCP server is registered"
		case found != want:
			hook.Info = "hook in " + h.path + " points at a different a2p2 binary: " + found
		default:
			hook.OK, hook.Info, hook.Fix = true, "unread-notice hook installed in "+h.path, ""
			if name == "codex" {
				// Codex runs a new hook only after /hooks approval; nothing
				// a2p2 can read says whether that happened.
				hook.Info += "; approve it in /hooks (Codex runs it only then; doctor cannot check that)"
			}
		}
		if !isReg && regErr == nil {
			reg.Info = "the a2p2 MCP server is not registered with " + name + " although its hook is installed"
		} else {
			reg.checkLaunch(command, o.Binary, regErr, "MCP server registered with "+name)
		}
		out = append(out, hook, reg)
	}
	for _, name := range Names[len(hookNames):] {
		if a := adapters[name]; a.cli != "" {
			if _, err := o.lookPath(a.cli); err == nil {
				out = append(out, a.doctor(name, o))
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
