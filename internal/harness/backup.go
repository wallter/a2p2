package harness

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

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

const (
	bakSuffix = ".a2p2.bak"
	newSuffix = ".a2p2.new"
)
