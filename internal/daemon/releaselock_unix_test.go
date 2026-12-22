//go:build unix

package daemon

import (
	"syscall"
	"testing"
)

func TestAReleasedLockIsFreeWhileAStartingProcessHoldsACopyOfItsFile(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	held, err := openLock(home)
	if err != nil {
		t.Fatal(err)
	}
	dup, err := syscall.Dup(int(held.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(dup)
	releaseLock(held)
	next, err := openLock(home)
	if err != nil {
		t.Fatalf("the next daemon finds the lock held: %v", err)
	}
	releaseLock(next)
}
