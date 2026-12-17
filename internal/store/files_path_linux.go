//go:build linux

package store

import (
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

const atNoAutomount = unix.AT_NO_AUTOMOUNT

func handlePath(f *os.File) (string, error) {
	return os.Readlink("/proc/self/fd/" + strconv.FormatUint(uint64(f.Fd()), 10))
}

var automountRoots []string
