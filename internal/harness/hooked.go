package harness

import (
	"fmt"
	"path/filepath"
	"strings"
)

// spec is what a harness with a hook file declares.
type spec struct {
	name    string // of the harness and of its program
	file    []string
	mcpFile []string // where its program keeps the MCP servers
	// add and remove are its program's flags of mcp add and mcp remove.
	add, remove []string
	envFlag     string   // of mcp add, where the server needs A2P2_HOME in its entry
	first       string   // the event that tells of unread mail
	named       bool     // events sit under a hook's name and are flat (agy.go)
	wake        []string // the events that start the wake hook
	asks        string   // the event of a permission prompt, where its hook may answer
}

var specs = map[string]spec{"claude": claudeSpec, "codex": codexSpec, "agy": agySpec}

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
	cli := h.spec.name
	if _, err := o.lookPath(cli); err != nil {
		return "", fmt.Errorf("%s is not on PATH; install it first, then run: a2p2 install %s", cli, name)
	}
	if _, err := resolve(h.path); err != nil {
		return "", err
	}
	// A hook file a2p2 will not edit is refused before anything changes.
	if _, err := h.place(h.spec.first, true, o); err != nil {
		return "", err
	}
	mcpFile, err := configFile(o, h.spec.mcpFile)
	if err != nil {
		return "", err
	}
	if err := writable(name, o, h.path, mcpFile); err != nil {
		return "", err
	}
	p := prefix(o)
	rep := []string{fmt.Sprintf("%sregister MCP server: %s mcp add a2p2 (%s)", p, cli, o.Binary)}
	if o.DryRun {
		rep = []string{"would run: " + cli + " " + quoteAll(mcpAdd(name, o))}
	}

	// What is there now is put back if the add fails.
	file, had, now, err := cliEntry(name, o)
	if err != nil {
		return "", err
	}
	rec, err := loadRecord(name, o)
	if err != nil {
		return "", err
	}
	first := rec == nil
	if first {
		if had {
			rep = append(rep, p+"replace the entry named a2p2 already in "+file+"; uninstall puts it back")
		}
		if !o.DryRun {
			if err := saveRecord(&record{Harness: name, File: file, Had: had, Prior: now}, o); err != nil {
				return "", err
			}
		}
	}
	if !o.DryRun {
		_ = o.run(cli, mcpRemove(name)...)
		if err := o.run(cli, mcpAdd(name, o)...); err != nil {
			return "", addFailed(name, o, &record{Harness: name, File: file, Had: had, Prior: now}, first, err)
		}
	}
	if name == "codex" {
		path, _ := codexConfig(o)
		rep = append(rep, fmt.Sprintf(codexByHand, path))
	}
	if h, err = loadHooks(name, o); err != nil {
		return strings.Join(rep, "\n"), err
	}

	c, err := h.place(h.spec.first, true, o)
	if err != nil {
		return strings.Join(rep, "\n"), err
	}
	var changed []string
	if c {
		changed = append(changed, h.spec.first)
	}
	for _, event := range h.spec.wake {
		switch c, err := h.place(event, true, o); {
		case err != nil: // a value that is not an array is left alone
			rep = append(rep, err.Error()+", so mail does not wake an idle session")
		case c:
			changed = append(changed, event)
		}
	}
	if h.spec.asks != "" {
		switch c, err := h.place(h.spec.asks, true, o); {
		case err != nil:
			rep = append(rep, err.Error()+", so permission prompts can be answered only in the session")
		case c:
			changed = append(changed, h.spec.asks)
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
			rep = append(rep, h.preview(changed, o)...)
		}
		if existed {
			rep = append(rep, "the file as it was before a2p2 first changed it is kept at "+h.path+bakSuffix+
				" until uninstall restores it")
		}
	}
	rep = append(rep, hooksOff(h, o)...)
	if name == "codex" {
		rep = append(rep, "Codex runs a new or changed hook only after you approve it: open Codex and type /hooks. Until then mail wakes no idle session")
	}
	return strings.Join(rep, "\n"), nil
}

// addFailed puts back the entry that was there before this install removed it
// for its mcp add, and says what happened. A first install then leaves no
// record.
func addFailed(name string, o Options, was *record, first bool, cause error) error {
	cli, state := specs[name].name, "no a2p2 entry was there before, so none is lost"
	if was.Had {
		state = "the a2p2 entry that was in " + was.File + " is back"
		if err := putBackCLIEntry(name, was); err != nil {
			state, first = "the a2p2 entry that was in "+was.File+" could not be put back ("+err.Error()+
				"); add it yourself:\n"+was.Prior, false
		}
	}
	if first {
		if err := dropRecord(name, o); err != nil {
			return LinedError{err}
		}
	}
	return LinedError{fmt.Errorf("%s mcp add failed: %w\n%s.\nFix what %s reports, then run: a2p2 install %s", cli, cause, state, cli, name)}
}

// hooksOff says which setting of the person keeps the installed hooks from
// running.
func hooksOff(h *hookFile, o Options) []string {
	if warn := h.rejection(); warn != "" {
		return []string{warn + "; " + rejectionFix}
	}
	if h.spec.named {
		if _, problem, fix := h.namedHook(); problem != "" {
			return []string{"warning: " + problem + ". " + fix}
		}
	}
	if h.spec.name == "claude" {
		if path := hooksDisabled(claudeSettings(o)); path != "" {
			return []string{`warning: "disableAllHooks" is on in ` + path + ", so Claude Code runs no hook: none tells of mail or wakes a session. Remove it there"}
		}
	}
	return nil
}

// uninstallHooked returns what it did, or "" where the harness has nothing of
// a2p2, and whether something of a2p2 stays.
func uninstallHooked(name string, o Options) (string, bool, error) {
	mcpFile, err := configFile(o, specs[name].mcpFile)
	if err != nil {
		return "", false, err
	}
	hooks, err := configFile(o, specs[name].file)
	if err != nil {
		return "", false, err
	}
	rec, err := loadRecord(name, o)
	if err != nil {
		return "", false, err
	}
	// Without a record, what runs a2p2 is still a2p2's.
	recorded := rec != nil
	if !recorded {
		if !mentionsA2p2(hooks, mcpFile) {
			return "", false, nil
		}
		rec = &record{Harness: name, File: mcpFile}
	}
	h, err := loadHooks(name, o)
	if err != nil {
		return "", false, err
	}
	if _, err := resolve(h.path); err != nil {
		return "", false, err
	}
	if err := rec.check(mcpFile, o); err != nil {
		return "", false, err
	}

	p := prefix(o)
	var changed []string
	for _, ev := range hookEvents(h.spec) {
		c, err := h.place(ev, false, o)
		if err != nil {
			return "", false, err
		}
		if c {
			changed = append(changed, ev)
		}
	}
	var rep []string
	done := func(left bool, err error) (string, bool, error) { return strings.Join(rep, "\n"), left, err }
	if len(changed) > 0 {
		if !o.DryRun {
			if err := h.write(false); err != nil {
				return "", false, err
			}
		}
		rep = append(rep, fmt.Sprintf("%sremove hook(s) %s from %s", p, strings.Join(changed, ", "), h.path))
	} else if recorded {
		rep = append(rep, "no a2p2 hooks found in "+h.path)
	}
	more, err := h.restore(o.DryRun)
	if err != nil {
		return "", false, err
	}
	rep = append(rep, more...)
	if !recorded {
		found, command, err := registered(name, o)
		switch {
		case !found:
			return done(false, err)
		case !isA2p2(command):
			rep = append(rep, "kept the entry named a2p2 in "+mcpFile+": it does not run a2p2")
			return done(false, nil)
		}
	}
	cli := h.spec.name
	remove := cli + " " + strings.Join(mcpRemove(name), " ")
	keptRecord, again := "", "run a2p2 uninstall "+name+" again"
	if recorded {
		keptRecord, again = "The install record is kept: ", "run uninstall again"
	}
	if _, err := o.lookPath(cli); err != nil {
		rep = append(rep, cli+" is not on PATH; skipped mcp remove. "+keptRecord+again+" once "+cli+" is back")
		return done(true, nil)
	}
	rep = append(rep, p+"unregister MCP server: "+remove)
	if !o.DryRun {
		if err := o.run(cli, mcpRemove(name)...); err != nil {
			rep = append(rep, "mcp remove reported: "+err.Error())

			still, _, rerr := registered(name, o)
			switch {
			case still:
				rep = append(rep, "the a2p2 MCP server is still registered with "+name+
					". "+keptRecord+again+" once "+remove+" works")
				return done(true, nil)
			case rerr != nil:
				return done(true, fmt.Errorf("could not read whether a2p2 is still registered with %s (%w); "+
					"%s%s", name, rerr, strings.ToLower(keptRecord), again))
			}
		}
	}
	if rec.Had {
		rep = append(rep, p+"put back the entry named a2p2 that install replaced, in "+rec.File)
		if !o.DryRun {
			if err := putBackCLIEntry(name, rec); err != nil {
				return done(true, err)
			}
		}
	}
	if !o.DryRun {
		if err := dropRecord(name, o); err != nil {
			return done(false, err)
		}
	}
	return done(false, nil)
}
