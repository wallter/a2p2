//go:build bench && !windows

package bench

import (
	"os"
	"syscall"
)

func fsyncRaw(f *os.File) error { return syscall.Fsync(int(f.Fd())) }
