package harness

import (
	"fmt"
	"path/filepath"
	"strings"
)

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
	for _, event := range h.spec.wake {
		switch c, err := h.place(name, event, true, o); {
		case err != nil: // a value that is not an array is left alone
			rep = append(rep, err.Error()+", so mail does not wake an idle session")
		case c:
			changed = append(changed, event)
		}
	}
	existed := h.existed
	if len(changed) == 0 {
		rep = append(rep, fmt.Sprintf("hooks already up to date in %s", h.path))
	} else {
		if !o.DryRun {
			if err := h.write(true); err != nil {
				return strings.Join(rep, "\n"), err
			}
		}
		rep = append(rep, fmt.Sprintf("%supdate hook(s) %s in %s", p, strings.Join(changed, ", "), h.path))
		if o.DryRun {
			rep = append(rep, h.preview(name, changed, o)...)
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
	return strings.Join(rep, "\n"), nil
}
