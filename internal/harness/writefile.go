package harness

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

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

var errChanged = errors.New("changed since a2p2 read it")

var beforeCheck = func(path string) {}

func writeGuarded(path string, b, was []byte, existed bool) error {
	return replaceFile(path, b, func(path string) error { return unchanged(path, was, existed) })
}

func removeGuarded(path string, was []byte) error {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err := unchanged(path, was, true); err != nil {
		return err
	}
	return os.Remove(path)
}

func unchanged(path string, was []byte, existed bool) error {
	beforeCheck(path)
	cur, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist) && !existed:
		return nil
	case err == nil && existed && bytes.Equal(cur, was):
		return nil
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return err
	}
	return fmt.Errorf("%s %w, so a2p2 left it as it is; run the command again", path, errChanged)
}

// writable refuses, before the first change of an install, a settings file
// that a2p2 could not replace: it makes a file in its folder, or in the nearest
// one that is there, and removes it.
func writable(name string, o Options, files ...string) error {
	if o.DryRun {
		return nil
	}
	for _, path := range files {
		path, err := resolve(path)
		if err != nil {
			return err
		}
		dir := filepath.Dir(path)
		for dir != filepath.Dir(dir) {
			if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
				break
			}
			dir = filepath.Dir(dir)
		}
		f, err := os.CreateTemp(dir, ".a2p2-*.tmp")
		if err != nil {
			return fmt.Errorf("a2p2 cannot write in %s, so it changed nothing (%w). Make that folder writable, then run: a2p2 install %s",
				dir, errors.Unwrap(err), name)
		}
		_ = f.Close()
		if err := os.Remove(f.Name()); err != nil {
			return err
		}
	}
	return nil
}

func writeOwn(path string, b []byte) error {
	return replaceFile(path, b, nil)
}

func replaceFile(path string, b []byte, check func(path string) error) error {
	path, err := resolve(path)
	if err != nil {
		return err
	}
	mode := os.FileMode(0o600)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".a2p2-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}

	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if check != nil {
		if err := check(path); err != nil {
			return err
		}
	}
	return os.Rename(tmp.Name(), path)
}
