package sessions

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
)

// places says where the harnesses of this user keep their things.
type places struct {
	home     string // of the user
	installs string // the install records of a2p2 (internal/harness, record.go)
	getenv   func(string) string
	lookPath func(string) (string, error)
}

func userPlaces(a2p2Home string) places {
	home, _ := os.UserHomeDir()
	return places{home: home, installs: filepath.Join(a2p2Home, "installs"), getenv: os.Getenv, lookPath: exec.LookPath}
}

// configs are the configuration folders of a harness that exist: the usual one,
// that of the variable env, and those a2p2 was installed into, since a daemon
// that runs as a service has no variables of a shell.
func (p places) configs(usual, env, records string) []string {
	dirs := []string{filepath.Join(p.home, usual)}
	if v := p.getenv(env); filepath.IsAbs(v) {
		dirs = append(dirs, filepath.Clean(v))
	}
	files, _ := filepath.Glob(filepath.Join(p.installs, records))
	for _, f := range files {
		var rec struct{ File string }
		if b, err := os.ReadFile(f); err == nil && json.Unmarshal(b, &rec) == nil && filepath.IsAbs(rec.File) {
			dirs = append(dirs, filepath.Dir(rec.File))
		}
	}
	var out, real []string
	for _, d := range dirs {
		r, err := filepath.EvalSymlinks(d)
		if err == nil && !slices.Contains(real, r) {
			out, real = append(out, d), append(real, r)
		}
	}
	return out
}

// program finds a harness's program as install and doctor do, on PATH. A
// service has a short PATH, so the folders of the usual installers follow.
func (p places) program(name string) (string, error) {
	if path, err := p.lookPath(name); err == nil && filepath.IsAbs(path) {
		return path, nil
	}
	dirs := []string{filepath.Join(p.home, ".local/bin"), filepath.Join(p.home, ".claude/local"), "/opt/homebrew/bin", "/usr/local/bin", filepath.Join(p.home, ".npm-global/bin")}
	nvm, _ := filepath.Glob(filepath.Join(p.home, ".nvm/versions/node/*/bin"))
	slices.Reverse(nvm)
	for _, d := range append(dirs, nvm...) {
		if path, err := p.lookPath(filepath.Join(d, name)); err == nil {
			return path, nil
		}
	}
	return "", errNotInstalled
}
