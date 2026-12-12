package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"
)

var (
	// lockLook is how long one look for a free lock takes before the
	// context is checked again.
	lockLook = time.Second
	// lockRest is how long a waiting daemon leaves a freed lock alone:
	// `a2p2 stop` looks for a free lock to see that the daemon has ended.
	lockRest = time.Second
)

// errWaitEnded: the context ended while takeLock waited. Not a failure.
var errWaitEnded = errors.New("stopped while waiting for the other daemon to end")

// takeLock takes the home's lock, which this process then holds for life:
// one daemon per home. If another daemon holds it, takeLock fails, or with
// wait it waits until that one has ended and takes over.
func takeLock(ctx context.Context, home string, lock *os.File, wait bool) error {
	for said := false; tryLock(lock) != nil; {
		if !wait {
			return fmt.Errorf("another a2p2 daemon is already running for %s", home)
		}
		if !said {
			slog.Info("another a2p2 daemon is running; this one takes over when it ends", "home", home)
			said = true
		}
		for !WaitStopped(home, lockLook) {
			if ctx.Err() != nil {
				return errWaitEnded
			}
		}
		select {
		case <-ctx.Done():
			return errWaitEnded
		case <-time.After(lockRest):
		}
	}
	return nil
}
