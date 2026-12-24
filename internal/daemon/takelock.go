package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

var (
	lockPoll = 250 * time.Millisecond

	lockRest = time.Second
)

var errWaitEnded = errors.New("stopped while waiting for the other daemon to end")

func takeLock(ctx context.Context, home string, wait bool) (*os.File, error) {
	free := true
	for said := false; ; {
		if wait && ctx.Err() != nil {
			return nil, errWaitEnded
		}
		pause := lockPoll
		f, err := openLock(home)
		switch {
		case err == nil && free:
			return f, nil
		case err == nil:
			f.Close()
			free, pause = true, lockRest
		case !lockHeld(err):
			return nil, fmt.Errorf("lock %s: %w", home, err)
		case !wait:
			return nil, fmt.Errorf("another a2p2 daemon is already running for %s", home)
		default:
			free = false
			if !said {
				slog.Info("another a2p2 daemon is running; this one takes over when it ends", "home", home)
				said = true
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
	}
}

const serviceLock = "lock.service"

func takeServiceLock(home string) *os.File {
	for range 20 {
		if f, err := openLockFile(home, serviceLock, os.O_CREATE); err == nil {
			return f
		}
		time.Sleep(lockPoll / 10)
	}
	slog.Warn("another daemon is this home's service already", "home", home)
	return nil
}

func serviceStands(home string) bool {
	f, err := openLockFile(home, serviceLock, 0)
	if err != nil {
		return lockHeld(err)
	}
	f.Close()
	return false
}

// WithLock runs do while this process holds the lock file, which it waits for
// up to within.
func WithLock(dir, name string, within time.Duration, do func()) error {
	for end := time.Now().Add(within); ; time.Sleep(5 * time.Millisecond) {
		f, err := openLockFile(dir, name, os.O_CREATE)
		if err == nil {
			defer releaseLock(f)
			do()
			return nil
		}
		if !lockHeld(err) || time.Now().After(end) {
			return err
		}
	}
}

func openLock(home string) (*os.File, error) { return openLockFile(home, "lock", os.O_CREATE) }

func openLockFile(home, name string, create int) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(home, name), create|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := tryLock(f); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// releaseLock frees the lock before it closes the file: a process this one is
// just starting holds a copy of the descriptor until its exec, and closing
// alone would leave the lock with that copy.
func releaseLock(f *os.File) {
	unlock(f)
	f.Close()
}
