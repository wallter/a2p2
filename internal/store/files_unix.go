//go:build !windows

package store

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

var syncDirFails func(dir string) bool

func syncDir(dir string) error {
	if syncDirFails != nil && syncDirFails(dir) {
		return errors.New("files: directory sync failed (test)")
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

var dirSyncDurable = true

const oNoFollow = syscall.O_NOFOLLOW

func fileIdent(f *os.File) (string, error) {
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return "", errors.New("files: no file identity on this system")
	}
	// WHY: include mtime with (dev, ino) because filesystems reuse inodes after unlink.
	return fmt.Sprintf("%x:%x:%x", uint64(sys.Dev), uint64(sys.Ino), st.ModTime().UnixNano()), nil
}

const oNonBlock = syscall.O_NONBLOCK

func driveRemote(string) bool { return false }

var sourceRoots = append([]string{"/dev", "/proc", "/sys", "/net"}, automountRoots...)

const shmDir = "/dev/shm"

func remoteOrDevice(p string) bool {
	for _, r := range sourceRoots {
		if len(p) >= len(r) && strings.EqualFold(p[:len(r)], r) && (len(p) == len(r) || p[len(r)] == '/') {
			if shmPath(p) {
				continue
			}
			return true
		}
	}
	return false
}

func shmPath(p string) bool {
	if strings.EqualFold(p, "/dev") {
		return true
	}
	return strings.EqualFold(p, shmDir) ||
		(len(p) > len(shmDir) && strings.EqualFold(p[:len(shmDir)], shmDir) && p[len(shmDir)] == '/')
}

func linkCount(f *os.File) int {
	st, err := f.Stat()
	if err != nil {
		return 0
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		return int(sys.Nlink)
	}
	return 0
}

func linkTarget(t string) string { return t }

func openLeafNoFollow(root *os.Root, name string, flags int, perm fs.FileMode) (*os.File, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return nil, ErrBadPath
	}
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	raw, err := dir.SyscallConn()
	if err != nil {
		return nil, err
	}
	var fd int
	var oerr error
	if cerr := raw.Control(func(dfd uintptr) {
		for {
			fd, oerr = unix.Openat(int(dfd), name, flags|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOCTTY, uint32(perm))
			if !errors.Is(oerr, unix.EINTR) {
				break
			}
		}
	}); cerr != nil {
		return nil, cerr
	}
	if oerr != nil {
		if errors.Is(oerr, unix.ELOOP) || errors.Is(oerr, unix.EMLINK) {
			return nil, ErrNotRegular
		}
		return nil, &os.PathError{Op: "open", Path: name, Err: oerr}
	}
	f := os.NewFile(uintptr(fd), name)
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !st.Mode().IsRegular() {
		f.Close()
		return nil, ErrNotRegular
	}
	return f, nil
}
