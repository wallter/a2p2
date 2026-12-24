package harness

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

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

// realFolder is p with the links in the path of its folder resolved, but not p
// itself. A file that install creates is recorded as it was named, and has
// another spelling once it is there and can be resolved.
func realFolder(p string) string {
	if dir, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
		return filepath.Join(dir, filepath.Base(p))
	}
	return p
}

func resolve(path string) (string, error) {
	st, err := os.Lstat(path)
	if err != nil || st.Mode()&os.ModeSymlink == 0 {
		return path, nil
	}
	r, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("%s is a symlink to a missing file; a2p2 will not replace the link. Fix or remove it, then run again", path)
	}
	return r, nil
}

func configFile(o Options, rel []string) (string, error) {
	if len(rel) > 0 && rel[0] == ".codex" {
		dir, err := envOr(o, "CODEX_HOME", ".codex")
		return filepath.Join(append([]string{dir}, rel[1:]...)...), err
	}
	if len(rel) > 0 && strings.HasPrefix(rel[0], ".claude") {
		in := rel
		if rel[0] == ".claude" {
			in = rel[1:]
		}
		if os.Getenv(claudeConfigDir) != "" && o.HomeDir == "" {
			dir, err := envOr(o, claudeConfigDir)
			return filepath.Join(append([]string{dir}, in...)...), err
		}
	}
	home, err := o.home()
	if err != nil {
		return "", err
	}
	return filepath.Join(append([]string{home}, rel...)...), nil
}
