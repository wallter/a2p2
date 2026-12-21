package node

import (
	"context"
	"errors"
	"maps"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

type pulling struct {
	done chan struct{}
	from string
	err  error
}

var errDownloads = &UserError{Code: ErrorRateLimited, Msg: "too many files are being downloaded; fetch this one when one of them is here"}

func (f *Files) pull(room, msg, sha, author string) (*pulling, error) {
	k := [3]string{room, msg, sha}
	f.mu.Lock()
	defer f.mu.Unlock()
	if p := f.pulls[k]; p != nil {
		return p, nil
	}
	if len(f.pulls) >= core.MaxDownloads {
		return nil, errDownloads
	}
	p := &pulling{done: make(chan struct{})}
	if !f.backgroundLocked(func() {
		ctx, cancel := context.WithTimeout(f.base, f.life)
		defer cancel()
		hs, err := f.holders(ctx, room, msg, sha, author)
		if err == nil {
			if p.from, err = f.downloadInTurn(ctx, room, msg, sha, hs); err != nil && !isLocal(err) {
				err = f.wantAfter(f.base, room, msg, sha)
			}
		}
		if f.base.Err() == nil {
			p.err = err
		}
		f.mu.Lock()
		delete(f.pulls, k)
		f.mu.Unlock()
		close(p.done)
	}) {
		return nil, context.Canceled
	}
	f.pulls[k] = p
	return p, nil
}

func (f *Files) wantAfter(ctx context.Context, room, msg, sha string) error {
	c, err := f.check(ctx, room, msg, sha, "")
	if err != nil || !c.listed || c.how != "" {
		return err
	}
	if _, err = f.notHere(ctx, FetchResult{}, room, msg, sha, "", c); err != nil {
		var ue *UserError
		if errors.As(err, &ue) && ue.Code == ErrorNotShown {
			return nil
		}
		return err
	}
	return nil
}

func (p *pulling) wait(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-p.done:
		return true
	case <-t.C:
	case <-ctx.Done():
	}
	return false
}

func unasked(err error) bool {
	hb := holderBusy{}
	return busyHere(err) || errors.As(err, &hb) && hb.skipped
}

func (f *Files) delay(peer string, d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	d = min(d, core.HolderDelayMax)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.later[peer] = time.Now().Add(d)
	return d
}

func (f *Files) dropDelays() {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	maps.DeleteFunc(f.later, func(_ string, t time.Time) bool { return !now.Before(t) })
}

func (f *Files) delayOf(peer string) time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return time.Until(f.later[peer])
}

func busyHere(err error) bool {
	return errors.Is(err, errPeerBusy) || errors.Is(err, errAllBusy) || errors.Is(err, errWriting)
}

func (f *Files) downloadInTurn(ctx context.Context, room, msg, sha string, holders []string) (string, error) {
	refused := map[string]int{}
	next := map[string]time.Time{}
	for {
		var busy []string
		localBusy := false
		var earliest time.Time
		last := errNoHolder
		for _, p := range holders {
			if nextAt := next[p]; time.Now().Before(nextAt) {
				busy = append(busy, p)
				if earliest.IsZero() || nextAt.Before(earliest) {
					earliest = nextAt
				}
				continue
			}
			from, err := f.download(ctx, room, msg, sha, []string{p})
			if err == nil {
				return from, nil
			}
			last = err
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			if isLocal(err) {
				return "", err
			}
			if hb := (holderBusy{}); errors.As(err, &hb) {
				if !hb.skipped {
					refused[p]++
				}
				nextAt := time.Now().Add(max(f.busyRetry, min(hb.after, core.HolderDelayMax)))
				next[p] = nextAt
				if earliest.IsZero() || nextAt.Before(earliest) {
					earliest = nextAt
				}
			}
			if busyHere(err) {
				localBusy = true
				busy = append(busy, p)
			} else if errors.Is(err, errHolderBusy) && refused[p] < core.BusyTries {
				busy = append(busy, p)
			}
		}
		if len(busy) == 0 {
			return "", last
		}
		if ok, _, _, err := f.ask(ctx, room, f.m.now(), f.keepRule(msg, sha)); err != nil {
			return "", localError{err}
		} else if !ok {
			return "", ErrFileGone
		}
		holders = busy
		var freedCh <-chan struct{}
		wait := f.busyRetry
		if localBusy {
			freedCh = f.tr.freed()
		} else if !earliest.IsZero() {
			if d := time.Until(earliest); d > 0 {
				wait = min(d, max(f.busyRetry, core.HolderDelayMax))
			} else {
				wait = time.Millisecond
			}
		}
		timer := time.NewTimer(wait)
		select {
		case <-freedCh:
			timer.Stop()
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return "", ctx.Err()
		}
	}
}
