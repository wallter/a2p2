//go:build unix

package sessions

import (
	"os/exec"
	"syscall"
)

// ownGroup lets the end of the context stop also what the program started.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
