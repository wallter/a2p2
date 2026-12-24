// The plugin files a2p2 adds to harnesses that have no hooks for a wake (D214).
// They hold no rules: they start a2p2 hook --event Wake and pass its lines on.

package harness

import (
	"bytes"
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

//go:embed plugins/*/*
var pluginFS embed.FS

const pluginMark = "written by a2p2 install; a2p2 uninstall removes it"

// pluginFile is an embedded file and its place in the harness's folder.
type pluginFile struct{ from, to string }

func (p pluginFile) text(o Options) []byte {
	b, err := pluginFS.ReadFile("plugins/" + p.from)
	if err != nil {
		panic(err) // embedded
	}
	return bytes.ReplaceAll(b, []byte(`"A2P2_BINARY"`), bytes.TrimSpace(encodeJSON(o.Binary)))
}

// path is where the file goes: beside the settings file, in the same folder.
func (a fileAdapter) pluginPath(p pluginFile, o Options) (string, error) {
	settings, err := a.path(o)
	return filepath.Join(filepath.Dir(settings), filepath.FromSlash(p.to)), err
}

// pluginState reads the files: some is that one is there, and same that all
// are as this a2p2 writes them. A file that a2p2 did not write is an error.
func (a fileAdapter) pluginState(o Options) (some, same bool, err error) {
	same = len(a.plugin) > 0
	for _, p := range a.plugin {
		path, err := a.pluginPath(p, o)
		if err != nil {
			return false, false, err
		}
		b, ok, err := readMaybe(path)
		switch {
		case err != nil:
			return false, false, err
		case ok && !bytes.Contains(b, []byte(pluginMark)):
			return false, false, fmt.Errorf("%s was not written by a2p2; move it, then run a2p2 install %s again", path, a.cli)
		}
		some, same = some || ok, same && ok && bytes.Equal(b, p.text(o))
	}
	return some, same, nil
}

// writePlugin writes the files and notes in the record which folders it made.
func (a fileAdapter) writePlugin(rec *record, o Options) (string, error) {
	_, same, err := a.pluginState(o)
	if err != nil || same || len(a.plugin) == 0 {
		return "", err
	}
	var paths []string
	for _, p := range a.plugin {
		path, err := a.pluginPath(p, o)
		if err != nil {
			return "", err
		}
		paths = append(paths, path)
		for d := filepath.Dir(path); !slices.Contains(rec.Made, d); d = filepath.Dir(d) {
			if _, err := os.Stat(d); err == nil {
				break
			}
			rec.Made = append(rec.Made, d)
		}
	}
	rep := prefixed(o.DryRun, "write the plugin that wakes an idle session on mail: "+strings.Join(paths, ", "))
	if o.DryRun {
		return rep, nil
	}
	if err := saveRecord(rec, o); err != nil {
		return "", err
	}
	for i, p := range a.plugin {
		if err := os.MkdirAll(filepath.Dir(paths[i]), 0o700); err != nil {
			return "", err
		}
		if err := writeOwn(paths[i], p.text(o)); err != nil {
			return "", err
		}
	}
	return rep, nil
}

// removePlugin removes the files a2p2 wrote with the bytecode Python made of
// them, and then the folders it made, if they are empty.
func (a fileAdapter) removePlugin(rec *record, o Options) (rep []string, err error) {
	for _, p := range a.plugin {
		path, err := a.pluginPath(p, o)
		if err != nil {
			return rep, err
		}
		if b, ok, err := readMaybe(path); err != nil {
			return rep, err
		} else if !ok || !bytes.Contains(b, []byte(pluginMark)) {
			continue
		}
		rep = append(rep, prefixed(o.DryRun, "remove "+path))
		if !o.DryRun {
			if err := os.Remove(path); err != nil {
				return rep, err
			}
			removeBytecode(path)
		}
	}
	if !o.DryRun {
		made := slices.Clone(rec.Made)
		slices.SortFunc(made, func(x, y string) int { return len(y) - len(x) })
		for _, d := range made {
			_ = os.Remove(d) // fails if something else is in it
		}
	}
	return rep, nil
}

func removeBytecode(path string) {
	module, isPython := strings.CutSuffix(filepath.Base(path), ".py")
	if !isPython {
		return
	}
	cache := filepath.Join(filepath.Dir(path), "__pycache__")
	files, _ := os.ReadDir(cache)
	for _, f := range files {
		if strings.HasPrefix(f.Name(), module+".") && strings.HasSuffix(f.Name(), ".pyc") {
			_ = os.Remove(filepath.Join(cache, f.Name()))
		}
	}
	_ = os.Remove(cache)
}
