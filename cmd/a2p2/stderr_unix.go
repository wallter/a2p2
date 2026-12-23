//go:build unix

package main

import (
	"os"
	"sync"

	"golang.org/x/sys/unix"
)

const stderrFd = 2

// stderrFile is stderr through a descriptor of its own. A write to descriptor 2
// ends a Go process by SIGPIPE when the reader is gone; a hint beside an answer
// that was printed must not, so here such a write only fails.
func stderrFile() *os.File {
	if os.Stderr.Fd() != stderrFd {
		return os.Stderr // a test put another file there
	}
	return ownStderr()
}

var ownStderr = sync.OnceValue(func() *os.File {
	fd, err := unix.FcntlInt(stderrFd, unix.F_DUPFD_CLOEXEC, stderrFd+1)
	if err != nil {
		return os.Stderr
	}
	return os.NewFile(uintptr(fd), os.Stderr.Name())
})
