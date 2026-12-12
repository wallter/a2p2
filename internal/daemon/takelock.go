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
	// lockPoll is how often a waiting daemon looks for a free lock.
	lockPoll = 250 * time.Millisecond
	// lockRest is how long a waiting daemon leaves a freed lock alone:
	// `a2p2 stop` looks for a free lock to see that the daemon has ended.
	lockRest = time.Second
)

// errWaitEnded: the context ended while takeLock waited. Not a failure.
var errWaitEnded = errors.New("stopped while waiting for the other daemon to end")

// takeLock takes the home's lock, which the caller holds for life by keeping
// the file open: one daemon per home. If another daemon holds it, takeLock
// fails, or with wait it waits until that one has ended. It opens the file
// anew each time, as a restored home has another one at the same path.
func takeLock(ctx context.Context, home string, wait bool) (*os.File, error) {
	free := true // false until a lock seen held was seen free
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

// serviceLock is the file a service's daemon (a2p2 daemon --wait) keeps
// locked while it runs or waits: clients leave starting the daemon to it.
const serviceLock = "lock.service"

// takeServiceLock takes the service's lock for life. A client that looks at
// it holds it for an instant, so it tries for a moment; without it (another
// service's daemon has it) the daemon works as before.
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

// serviceStands reports whether a service's daemon runs or waits for home.
func serviceStands(home string) bool {
	f, err := openLockFile(home, serviceLock, 0)
	if err != nil {
		return lockHeld(err)
	}
	f.Close()
	return false
}

// openLock opens the home's lock file and locks it. Closing it unlocks it.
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
