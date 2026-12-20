//go:build unix

package daemon

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

const localKeyRequired = false

func makeHome(home string) error { return os.MkdirAll(home, 0o700) }

func checkPrivate(fi os.FileInfo, home string) error {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		return fmt.Errorf("%s is owned by another user", home)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s is accessible to other users (mode %o); run: chmod 700 %s", home, fi.Mode().Perm(), home)
	}
	return nil
}

func checkAncestors(home string) (warns []string, err error) {
	abs := home
	if !filepath.IsAbs(home) {
		wd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		abs = wd + "/" + home
	}
	groups, _ := os.Getgroups()
	w := &walk{home: home, uid: os.Getuid(), gid: os.Getgid(), groups: groups, lookup: privateGroup}
	if _, err := w.resolve("/", abs); err != nil {
		return nil, err
	}
	return w.warns, nil
}

var privateGroup = ownPrivateGroup

func ownPrivateGroup() bool {
	u, err := user.Current()
	if err != nil || u.Username == "" {
		return false
	}
	g, err := user.LookupGroupId(strconv.Itoa(os.Getgid()))
	return err == nil && g.Name == u.Username
}

type walk struct {
	home     string
	uid, gid int
	groups   []int
	groupOK  bool

	lookup func() bool
	links  int
	warns  []string
	chain  []step
}

func (w *walk) private() bool {
	if w.lookup != nil {
		w.groupOK, w.lookup = w.lookup(), nil
	}
	return w.groupOK
}

type step struct {
	perm    os.FileMode
	gid     int
	foreign bool
}

func (w *walk) reachable(h int, in bool) bool {
	for _, s := range w.chain {
		var x os.FileMode
		switch {
		case h >= 0 && s.gid == h && in:
			x = 0o010
		case h >= 0 && s.gid == h:
			x = 0o001
		default:
			x = 0o011
		}
		if s.foreign {
			x |= 0o100
		}
		if s.perm&x == 0 {
			return false
		}
	}
	return true
}

func (w *walk) push(fi os.FileInfo) {
	s := step{perm: fi.Mode().Perm()}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		s.gid = int(st.Gid)
		s.foreign = int(st.Uid) != w.uid && st.Uid != 0
	}
	w.chain = append(w.chain, s)
}

func (w *walk) inGroup(gid int) bool {
	return gid == w.gid || slices.Contains(w.groups, gid)
}

const maxLinks = 40

func (w *walk) resolve(cur, p string) (string, error) {
	if filepath.IsAbs(p) {
		cur = "/"
		w.chain = w.chain[:0]
		if err := w.checkDir(cur); err != nil {
			return "", err
		}
	}
	for _, name := range strings.Split(p, "/") {
		switch name {
		case "", ".":
			continue
		case "..":
			if cur != "/" {
				cur = filepath.Dir(cur)
				w.chain = w.chain[:len(w.chain)-1]
			}
			continue
		}
		next := filepath.Join(cur, name)
		fi, err := os.Lstat(next)
		if err != nil {
			return "", err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			if w.links++; w.links > maxLinks {
				return "", fmt.Errorf("%s: too many links above the a2p2 home %s", next, w.home)
			}
			if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != w.uid && st.Uid != 0 {
				return "", fmt.Errorf("%s, a link above the a2p2 home %s, is owned by another user; "+
					"keep the home under directories and links only you and root control", next, w.home)
			}
			target, err := os.Readlink(next)
			if err != nil {
				return "", err
			}
			if cur, err = w.resolve(cur, target); err != nil {
				return "", err
			}
			continue
		}
		if !fi.IsDir() {
			return "", fmt.Errorf("%s, above the a2p2 home %s, is not a directory", next, w.home)
		}
		if err := w.check(next, fi); err != nil {
			return "", err
		}
		w.push(fi)
		cur = next
	}
	return cur, nil
}

func (w *walk) checkDir(dir string) error {
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if err := w.check(dir, fi); err != nil {
		return err
	}
	w.push(fi)
	return nil
}

func (w *walk) check(dir string, fi os.FileInfo) error {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	mode, sticky := fi.Mode().Perm(), fi.Mode()&os.ModeSticky != 0
	gid := int(st.Gid)
	if int(st.Uid) != w.uid && st.Uid != 0 {
		if !w.reachable(-1, false) {
			return nil
		}
		return fmt.Errorf("%s, a directory above the a2p2 home %s, is owned by another user; "+
			"keep the home under directories only you and root control", dir, w.home)
	}
	if sticky || mode&0o022 == 0 {
		return nil
	}
	if mode&0o002 != 0 && w.reachable(gid, false) {
		return fmt.Errorf("%s, a directory above the a2p2 home %s, can be changed by other users (mode %o); "+
			"run: chmod o-w %s, or move the home", dir, w.home, mode, dir)
	}
	switch {
	case mode&0o020 == 0 || !w.reachable(gid, true):
	case !w.inGroup(gid):
		return fmt.Errorf("%s, a directory above the a2p2 home %s, can be changed by other users: "+
			"its group %s, which you are not in, can write it (mode %o); run: chmod g-w %s, or move the home",
			dir, w.home, groupName(gid), mode, dir)
	case gid == w.gid && w.private():
	default:
		w.warns = append(w.warns, fmt.Sprintf("%s, a directory above the a2p2 home, can be changed by every member of its group %s (mode %o); "+
			"anyone else in that group could replace the home. To close this, run: chmod g-w %s", dir, groupName(gid), mode, dir))
	}
	return nil
}

func groupName(gid int) string {
	if g, err := user.LookupGroupId(strconv.Itoa(gid)); err == nil && g.Name != "" {
		return g.Name + " (" + strconv.Itoa(gid) + ")"
	}
	return strconv.Itoa(gid)
}

func tryLock(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}

func lockHeld(err error) bool { return err == syscall.EWOULDBLOCK }

func unlock(f *os.File) { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }

func umask(mask int) int { return syscall.Umask(mask) }

func startDetached(cmd *exec.Cmd) (*exec.Cmd, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd, cmd.Start()
}

func listenLocal(sock string) (net.Listener, error) {
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(sock, 0o600); err != nil {
		ln.Close()
		return nil, err
	}
	return ln, nil
}
