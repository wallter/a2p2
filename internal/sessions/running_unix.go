//go:build !windows

package sessions

import (
	"os"
	"syscall"
)

// running reports whether the process is there.
func running(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	return err == nil && p.Signal(syscall.Signal(0)) == nil
}
