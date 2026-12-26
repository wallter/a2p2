package remote

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"time"
)

const (
	keepRetryMin = time.Second
	keepRetryMax = 15 * time.Second // while the other computer does not answer: it may be back at any time
	keepSoon     = time.Hour        // after that long without an answer the waits grow to keepAwayMax
	keepAwayMax  = time.Minute
	keepAskMax   = 10 * time.Minute // while it answers but takes no link: too old, or no longer in a shared room
	keepLived    = 30 * time.Second // a link that lasted this long begins the waits anew
	keepLook     = time.Minute      // a permission also ends by its date, which gives no signal
)

// Keeper keeps a link open from this computer to each one that may control it, so that they reach it although it
// may only connect out.
type Keeper struct {
	// Granted lists the computers with a permission now.
	Granted func() []string
	// Changed says that Granted has other computers now.
	Changed <-chan struct{}
	// NetChanged says that the open links cannot be trusted: all are ended and opened again.
	NetChanged <-chan struct{}
	// Hold opens a link to a computer and returns when it has ended, with ErrUnreachable if it was open or the
	// computer did not answer, or with why the computer took none.
	Hold func(ctx context.Context, computer string) error
}

// Run returns once ctx has ended and every link is closed.
func (k Keeper) Run(ctx context.Context) {
	type loop struct {
		stop context.CancelFunc
		done chan struct{}
	}
	loops := map[string]loop{}
	end := func(keep map[string]bool) {
		for c, l := range loops {
			if !keep[c] {
				l.stop()
			}
		}
		for c, l := range loops {
			if !keep[c] {
				<-l.done
				delete(loops, c)
			}
		}
	}
	defer end(nil)
	look := time.NewTicker(keepLook)
	defer look.Stop()
	for ctx.Err() == nil {
		want := map[string]bool{}
		for _, c := range k.Granted() {
			want[c] = true
		}
		end(want)
		for c := range want {
			if _, ok := loops[c]; ok {
				continue
			}
			lctx, stop := context.WithCancel(ctx)
			l := loop{stop, make(chan struct{})}
			loops[c] = l
			go func() {
				defer close(l.done)
				k.keep(lctx, c)
			}()
		}
		select {
		case <-ctx.Done():
		case <-k.Changed:
		case <-look.C:
		case <-k.NetChanged:
			end(nil)
		}
	}
}

func (k Keeper) keep(ctx context.Context, computer string) {
	away := time.Now()
	for tries := 0; ctx.Err() == nil; tries++ {
		began := time.Now()
		err := k.Hold(ctx, computer)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, ErrUnreachable) && time.Since(began) >= keepLived {
			tries, away = 0, time.Now()
		}
		wait := retryAfter(tries, time.Since(away), err)
		slog.Debug("no remote control link", "computer", computer[:min(len(computer), 12)], "why", err, "again_in", wait)
		t := time.NewTimer(wait)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
		}
	}
}

func retryAfter(tries int, away time.Duration, err error) time.Duration {
	most := keepAskMax
	switch {
	case !errors.Is(err, ErrUnreachable):
	case away < keepSoon:
		most = keepRetryMax
	default:
		most = keepAwayMax
	}
	d := min(keepRetryMin<<min(tries, 10), most)
	return time.Duration(float64(d) * (0.8 + 0.2*rand.Float64()))
}
