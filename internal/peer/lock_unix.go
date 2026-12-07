//go:build unix

package peer

import (
	"os"
	"syscall"
)

// tryLockFile takes an exclusive lock on f without waiting. The system
// drops it when f is closed or the process ends, so a crash leaves no lock.
func tryLockFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}

func unlockFile(f *os.File) { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }
