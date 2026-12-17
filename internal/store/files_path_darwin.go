//go:build darwin

package store

import (
	"bytes"
	"os"
	"syscall"
	"unsafe"
)

func handlePath(f *os.File) (string, error) {
	buf := make([]byte, 1024)
	rc, err := f.SyscallConn()
	if err != nil {
		return "", err
	}
	var errno syscall.Errno
	if err := rc.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_FCNTL, fd, syscall.F_GETPATH, uintptr(unsafe.Pointer(&buf[0])))
	}); err != nil {
		return "", err
	}
	if errno != 0 {
		return "", errno
	}
	if i := bytes.IndexByte(buf, 0); i >= 0 {
		buf = buf[:i]
	}
	return string(buf), nil
}

var automountRoots = []string{"/Network", "/home",
	"/System/Volumes/Data/net", "/System/Volumes/Data/home", "/System/Volumes/Data/Network"}

const atNoAutomount = 0
