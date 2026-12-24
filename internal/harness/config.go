package harness

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

func envOr(o Options, env string, def ...string) (string, error) {
	if o.HomeDir == "" {
		if v := os.Getenv(env); v != "" {
			return filepath.Abs(v)
		}
	}
	home, err := o.home()
	if err != nil {
		return "", err
	}
	return filepath.Join(append([]string{home}, def...)...), nil
}

func readMaybe(path string) ([]byte, bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	return b, err == nil, err
}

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
	orig, existed, err := readMaybe(path)
	if err != nil {
		return "", err
	}
	b, err := a.add(orig, o)
	if err != nil {
		return "", err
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
			return "", err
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
	case errors.Is(err, errMCPArgs):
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

func writeExclusiveNoSymlink(path string, b []byte) error {
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("%s already exists; refusing to overwrite", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(b)
	cerr := f.Close()
	if werr != nil {
		_ = os.Remove(path)
		return werr
	}
	if cerr != nil {
		_ = os.Remove(path)
		return cerr
	}
	return nil
}

func readRegularNoSymlink(path string) ([]byte, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%s is a symlink; refusing to follow", path)
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	return os.ReadFile(path)
}

func isStrictAncestorDir(filePath, candidate string) bool {
	if candidate == "" {
		return false
	}
	cand := filepath.Clean(candidate)
	cur := filepath.Dir(filepath.Clean(filePath))
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return false
		}
		if cur == cand {
			return true
		}
		cur = parent
	}
}

func saveRecorded(path string, existed bool, orig, b []byte, record bool) error {
	bakInfo, bakErr := os.Lstat(path + bakSuffix)
	if bakErr != nil && !errors.Is(bakErr, os.ErrNotExist) {
		return bakErr
	}
	if bakErr == nil && bakInfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symlink; refusing to use it as a backup", path+bakSuffix)
	}
	newInfo, newErr := os.Lstat(path + newSuffix)
	if newErr != nil && !errors.Is(newErr, os.ErrNotExist) {
		return newErr
	}
	if newErr == nil && newInfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symlink; refusing to use it as a marker", path+newSuffix)
	}
	first := record && errors.Is(bakErr, os.ErrNotExist) && errors.Is(newErr, os.ErrNotExist)
	var made []string
	cleanup := func() {
		if !first {
			return
		}
		_ = os.Remove(path + bakSuffix)
		_ = os.Remove(path + newSuffix)
		for _, d := range made {
			if st, err := os.Lstat(d); err == nil && st.IsDir() {
				_ = os.Remove(d)
			}
		}
	}
	if first && !existed {
		for d := filepath.Dir(path); ; d = filepath.Dir(d) {
			if _, err := os.Stat(d); err == nil || d == filepath.Dir(d) {
				break
			}
			made = append(made, d)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		if err := writeExclusiveNoSymlink(path+newSuffix, []byte(strings.Join(made, "\n"))); err != nil {
			cleanup()
			return err
		}
	}
	if first && existed {
		if err := writeExclusiveNoSymlink(path+bakSuffix, orig); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		cleanup()
		return err
	}
	err := writeGuarded(path, b, orig, existed)
	if err != nil && first {
		cleanup()
	}
	return err
}

func restoreRecorded(path string, cur, disk []byte, onDisk, empty bool, eq func(a, b []byte) bool, dry bool) ([]string, error) {
	var rep []string
	orig, err := readRegularNoSymlink(path + bakSuffix)
	switch {
	case err == nil:
		if !eq(orig, cur) {

			rep = append(rep, "kept "+path+bakSuffix+": the file has changed since a2p2 first edited it; compare the two and delete the backup yourself")
			break
		}
		rep = append(rep, prefixed(dry, "restore "+path+" from "+path+bakSuffix))
		if !dry {
			if err := writeGuarded(path, orig, disk, onDisk); err != nil {
				return nil, err
			}
			disk, onDisk = orig, true
		}
		rep = append(rep, prefixed(dry, "remove "+path+bakSuffix))
		if !dry {
			if err := os.Remove(path + bakSuffix); err != nil {
				return nil, err
			}
		}
	case !errors.Is(err, os.ErrNotExist):
		return nil, err
	}
	made, err := readRegularNoSymlink(path + newSuffix)
	switch {
	case err == nil:
		if empty {
			rep = append(rep, prefixed(dry, "remove "+path+", which a2p2 created"))
			if !dry && onDisk {
				if err := removeGuarded(path, disk); err != nil && !errors.Is(err, os.ErrNotExist) {
					return nil, err
				}
			}
		}
		if !dry {
			if err := os.Remove(path + newSuffix); err != nil {
				return nil, err
			}
			if empty {

				file := realFolder(path) // before its folders go
				for _, d := range strings.Split(string(made), "\n") {
					if d == "" || !isStrictAncestorDir(file, realFolder(d)) {
						continue
					}
					if st, err := os.Lstat(d); err == nil && st.IsDir() {
						_ = os.Remove(d)
					}
				}
			}
		}
	case !errors.Is(err, os.ErrNotExist):
		return nil, err
	}
	return rep, nil
}
