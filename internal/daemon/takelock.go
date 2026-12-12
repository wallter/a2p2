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

// openLock opens the home's lock file and locks it. Closing it unlocks it.
func openLock(home string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(home, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := tryLock(f); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
