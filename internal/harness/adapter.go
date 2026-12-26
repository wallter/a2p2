package harness

import (
	"bytes"
	"fmt"
	"strings"
)

type fileAdapter struct {
	cli   string
	path  func(o Options) (string, error)
	what  string
	add   func(b []byte, o Options) ([]byte, error)
	del   func(b []byte) ([]byte, bool, error)
	prior func(b []byte) (bool, string, error)
	put   func(b []byte, prior string) ([]byte, error)
	empty func(b []byte) bool
	same  func(a, b []byte) bool
	find  func(o Options) (found bool, command string, err error)
	notes []string

	plugin []pluginFile
	todo   func(o Options) string // what the person must do before the plugin runs, or ""
}

const restartNote = "start a new session: one that is open has neither the tools nor the wake"

var adapters = map[string]fileAdapter{
	"opencode": opencodeAdapter,
	"hermes":   hermesAdapter,
	"pi":       piAdapter,
}

// HasPlugin reports whether a plugin of a2p2 wakes the harness's sessions. It
// answers each wake on the hook's stdin: true once the harness took it.
func HasPlugin(name string) bool { return len(adapters[name].plugin) > 0 }

func (a fileAdapter) install(name string, o Options) (string, error) {
	path, err := a.path(o)
	if err != nil {
		return "", err
	}
	if _, err := o.lookPath(a.cli); err != nil {
		return "", fmt.Errorf("%s is not on PATH; install it first, then run: a2p2 install %s", a.cli, name)
	}
	if path, err = resolve(path); err != nil {
		return "", err
	}
	if _, _, err := a.pluginState(o); err != nil { // before anything changes
		return "", err
	}
	files := []string{path}
	for _, p := range a.plugin {
		file, err := a.pluginPath(p, o)
		if err != nil {
			return "", err
		}
		files = append(files, file)
	}
	if err := writable(name, o, files...); err != nil {
		return "", err
	}
	orig, existed, err := readMaybe(path)
	if err != nil {
		return "", err
	}
	b, err := a.add(orig, o)
	if err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	p := prefix(o)
	rec, err := loadRecord(name, o)
	if err != nil {
		return "", err
	}
	var rep []string
	if rec == nil || ofPiSkill(rec) {
		had, prior, err := a.prior(orig)
		if err != nil {
			return "", err
		}
		rec = &record{Harness: name, File: path, Had: had, Prior: prior}
		if had {
			rep = append(rep, p+"replace the entry named a2p2 already in "+path+"; uninstall puts it back")
		}
		if !o.DryRun {
			if err := saveRecord(rec, o); err != nil {
				return "", err
			}
		}
	}
	same := existed && bytes.Equal(b, orig)
	if same {
		rep = append(rep, fmt.Sprintf("%s already up to date in %s", a.what, path))
	} else {
		rep = append(rep, fmt.Sprintf("%swrite %s in %s (%s)", p, a.what, path, o.Binary))
		if !o.DryRun {
			if err := saveRecorded(path, existed, orig, b, true); err != nil {
				return "", err
			}
		}
		if existed {
			rep = append(rep, "the file as it was before a2p2 first changed it is kept at "+path+bakSuffix+
				" until uninstall restores it")
		}
	}
	plugin, err := a.writePlugin(rec, o)
	if err != nil {
		return "", err
	}
	if plugin != "" {
		rep = append(rep, plugin)
	} else if same {
		return strings.Join(rep, "\n"), nil
	}
	if a.todo != nil && !o.DryRun {
		if todo := a.todo(o); todo != "" {
			rep = append(rep, todo)
		}
	}
	return strings.Join(append(rep, a.notes...), "\n"), nil
}

func (a fileAdapter) uninstall(name string, o Options) (string, error) {
	rec, err := loadRecord(name, o)
	if err != nil {
		return "", err
	}
	if rec == nil {
		return noRecord(name, o), nil
	}
	path, err := a.path(o)
	if err != nil {
		return "", err
	}
	if path, err = resolve(path); err != nil {
		return "", err
	}
	if err := rec.check(path, o); err != nil {
		return "", err
	}
	cur, existed, err := readMaybe(path)
	if err != nil {
		return "", err
	}
	var rep []string
	disk, onDisk := cur, existed
	if existed {
		b, had, err := a.del(cur)
		if err != nil {
			return "", fmt.Errorf("%s: %w", path, err)
		}
		if had {
			rep = append(rep, prefixed(o.DryRun, "remove "+a.what+" from "+path))
		}
		if rec.Had {
			if b, err = a.put(b, rec.Prior); err != nil {
				return "", err
			}
			rep = append(rep, prefixed(o.DryRun, "put back the entry named a2p2 that install replaced"))
		}
		switch {
		case o.DryRun || bytes.Equal(b, cur):
		case len(b) == 0:
			if err := removeGuarded(path, cur); err != nil {
				return "", err
			}
			onDisk = false
		default:
			if err := writeGuarded(path, b, cur, true); err != nil {
				return "", err
			}
			disk = b
		}
		cur = b
	}
	if !existed && rec.Had {
		rep = append(rep, path+" is gone, so the entry named a2p2 that install replaced was not put back; it was: "+rec.Prior)
	}
	if len(rep) == 0 {
		rep = append(rep, "no "+a.what+" found in "+path)
	}
	gone, err := a.removePlugin(rec, o)
	if err != nil {
		return "", err
	}
	rep = append(rep, gone...)
	more, err := restoreRecorded(path, cur, disk, onDisk, existed && a.empty(cur), a.same, o.DryRun)
	if err != nil {
		return "", err
	}
	if !o.DryRun {
		if err := dropRecord(name, o); err != nil {
			return "", err
		}
	}
	return strings.Join(append(rep, more...), "\n"), nil
}
