package harness

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

func checkBinary(o Options) (warn string, err error) {
	bin := o.Binary
	if strings.ContainsFunc(bin, unicode.IsControl) {
		return "", fmt.Errorf("the path of this a2p2 binary has a control character (%q); move it to a plain directory, then run that copy's install", bin)
	}
	paths := []string{filepath.Clean(bin)}
	real, err := filepath.EvalSymlinks(bin)
	switch {
	case err == nil && real != paths[0]:
		paths = append(paths, real)
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return "", err
	}
	for _, p := range paths {
		w, err := checkPath(p, bin)
		if err != nil {
			return "", err
		}
		if warn == "" {
			warn = w
		}
	}
	return warn, nil
}

func checkPath(path, bin string) (warn string, err error) {
	fix := "; copy a2p2 to a directory only you can change, such as ~/.local/bin, and run that copy's install"
	for _, root := range tempRoots() {
		r, err := filepath.EvalSymlinks(root)
		if within(path, root) || err == nil && within(path, r) {
			return "", fmt.Errorf("%s is in a temporary directory (%s): it can be deleted, and then another program could take its path%s", bin, root, fix)
		}
	}
	for _, part := range strings.Split(path, "/") {
		if strings.HasPrefix(part, "go-build") {
			return "", fmt.Errorf("%s is in Go's build cache (go run): it is deleted after the run%s", bin, fix)
		}
	}

	var chain []string
	for p := path; ; p = filepath.Dir(p) {
		if stopAt != "" && !within(p, stopAt) {
			break
		}
		chain = append([]string{p}, chain...)
		if p == filepath.Dir(p) {
			break
		}
	}
	uid := os.Getuid()
	others, group := true, true
	for _, p := range chain {
		fi, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if fi.Mode()&os.ModeSymlink != 0 {

			continue
		}
		perm := fi.Mode().Perm()
		owner, known := fileOwner(fi)
		if others && perm&0o002 != 0 {
			return "", fmt.Errorf("%s can be changed by every user on this machine, so another user could replace %s%s", p, bin, fix)
		}
		if others && known && owner != 0 && owner != uid {
			return "", fmt.Errorf("%s belongs to another user (uid %d), who could replace %s%s", p, owner, bin, fix)
		}
		if group && perm&0o020 != 0 && warn == "" {
			warn = "warning: " + p + " can be changed by its group, whose members could replace " + bin + "; if that group is not only administrators, copy a2p2 to a directory only you can change"
		}
		if fi.IsDir() && known && (owner == uid || owner == 0) {
			others = others && perm&0o001 != 0
			group = group && perm&0o010 != 0
		}
	}
	return warn, nil
}

var (
	tempRoots = func() []string { return []string{os.TempDir(), "/tmp", "/var/tmp", "/dev/shm"} }
	stopAt    = ""
)

func within(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func binaryCheck(o Options) (Check, bool) {
	warn, err := checkBinary(o)
	switch {
	case err != nil:
		return Check{Name: "a2p2 binary", Info: err.Error(), Fix: "copy a2p2 to a directory only you can change, such as ~/.local/bin, and run that copy's install"}, true
	case warn != "":
		return Check{Name: "a2p2 binary", OK: true, Info: warn}, true
	}
	return Check{}, false
}
