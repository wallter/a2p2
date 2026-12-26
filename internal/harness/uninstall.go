package harness

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func uninstall(name string, o Options) (rep string, left bool, err error) {
	if a, ok := adapters[name]; ok {
		rep, err = a.uninstall(name, o)
		return rep, false, err
	}
	if _, ok := specs[name]; !ok {
		return "", false, fmt.Errorf("unknown harness %q (want one of %s)", name, strings.Join(Names, ", "))
	}
	return uninstallHooked(name, o)
}

// mentionsA2p2 keeps an uninstall without a record from reading, and failing
// on, settings that have nothing of a2p2.
func mentionsA2p2(files ...string) bool {
	return slices.ContainsFunc(files, func(path string) bool {
		b, err := os.ReadFile(path)
		return err == nil && bytes.Contains(b, []byte("a2p2"))
	})
}

// UninstallAll takes every harness. Its report says what each had of a2p2, and
// its error names those where something of a2p2 stays.
func UninstallAll(o Options) (string, error) {
	if goos == "windows" {
		return "harnesses are not supported on Windows, so none has anything of a2p2", nil
	}
	var rep, none, stays []string
	for _, name := range Names {
		r, left, err := uninstall(name, o)
		if err != nil {
			r, left = strings.TrimPrefix(r+"\nfailed: "+err.Error(), "\n"), true
		}
		if r == "" {
			none = append(none, name)
			continue
		}
		if left {
			stays = append(stays, name)
		}
		rep = append(rep, name+":\n  "+strings.ReplaceAll(r, "\n", "\n  "))
	}
	others, err := otherClaudeFolders(o)
	if err != nil {
		return strings.Join(rep, "\n"), err
	}
	if len(others) > 0 && !slices.Contains(stays, "claude") {
		stays = append(stays, "claude")
	}
	if len(none) > 0 {
		rep = append(rep, "nothing of a2p2 in "+strings.Join(none, ", "))
	}
	rep = append(rep, others...)
	if len(stays) > 0 {
		return strings.Join(rep, "\n"), fmt.Errorf("something of a2p2 stays in %s: see above, then run a2p2 uninstall --all again",
			strings.Join(stays, ", "))
	}
	return strings.Join(rep, "\n"), nil
}

// otherClaudeFolders says how to uninstall from the configuration folders of
// Claude Code that a record names and this run does not use.
func otherClaudeFolders(o Options) (lines []string, err error) {
	dir, err := o.stateDir(false)
	if err != nil {
		return nil, err
	}
	home, err := o.home()
	if err != nil {
		return nil, err
	}
	records, err := filepath.Glob(filepath.Join(dir, "claude*.json"))
	if err != nil {
		return nil, err
	}
	for _, path := range records {
		if filepath.Base(path) == recordKey("claude", o)+".json" {
			continue
		}
		var r record
		b, err := os.ReadFile(path)
		if err == nil {
			err = json.Unmarshal(b, &r)
		}
		if err != nil {
			return nil, fmt.Errorf("%s is not a valid install record (%w); move it aside to continue", path, err)
		}
		folder := filepath.Dir(r.File)
		command := claudeConfigDir + "=" + quote(folder) + " a2p2 uninstall claude"
		if folder == home {
			command = "env -u " + claudeConfigDir + " a2p2 uninstall claude"
		}
		lines = append(lines, "Claude Code has a2p2 in "+folder+" too. Run: "+command)
	}
	return lines, nil
}
