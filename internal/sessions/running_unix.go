//go:build !windows

package sessions

import (
	"os"
	"syscall"
)

// Running reports whether the process is there.
func Running(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	return err == nil && p.Signal(syscall.Signal(0)) == nil
}
