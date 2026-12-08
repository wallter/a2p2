//go:build unix

package a2p2

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// CheckHome refuses a home whose socket could be an impostor's (B5): the
// home must be a directory of this user's that no one else may enter, and
// no directory on the way to it may be one that another user can change
// (owned by another user than this one or root, or writable by others
// without the sticky bit). This is a shorter form of the daemon's own walk
// (internal/daemon, checkAncestors): links are resolved first and their
// targets walked, rather than each link's owner being checked, and a
// directory writable by a group is accepted.
//
// It returns the resolved path, which the caller dials.
func CheckHome(home string) (string, error) {
	fi, err := os.Lstat(home)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("%s is not a directory (symlinks are not followed)", home)
	}
	if err := ownedPrivate(fi, home); err != nil {
		return "", err
	}
	abs, err := filepath.Abs(home)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	return real, checkAncestors(real)
}

// CheckPrivateDir is CheckHome for the bridge's own home (B5).
func CheckPrivateDir(dir string) error { _, err := CheckHome(dir); return err }

func ownedPrivate(fi os.FileInfo, path string) error {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		return fmt.Errorf("%s is owned by another user", path)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s is accessible to other users (mode %o); run: chmod 700 %s", path, fi.Mode().Perm(), path)
	}
	return nil
}

func checkAncestors(real string) error {
	uid := os.Getuid()
	dir := "/"
	parts := strings.Split(strings.TrimPrefix(real, "/"), "/")
	for i := 0; i <= len(parts); i++ {
		fi, err := os.Lstat(dir)
		if err != nil {
			return err
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if ok && int(st.Uid) != uid && st.Uid != 0 {
			return fmt.Errorf("%s, above the home, is owned by another user", dir)
		}
		if fi.Mode().Perm()&0o002 != 0 && fi.Mode()&os.ModeSticky == 0 {
			return fmt.Errorf("%s, above the home, may be changed by any user", dir)
		}
		if i < len(parts) {
			dir = filepath.Join(dir, parts[i])
		}
	}
	return nil
}
