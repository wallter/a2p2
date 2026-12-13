package node

// Downloads that outlive the fetch that started them (PROTOCOL 10.6,
// D97): the machine runs at most one per room, message and file, a fetch
// waits for it as long as its caller said, and a later fetch joins it.
// Who is asked, and every permission, stay getFrom's.

import (
	"context"
	"errors"
	"maps"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// pulling is a download in progress or just ended. from and err are set
// before done is closed.
type pulling struct {
	done chan struct{}
	from string // who served it
	err  error  // this machine failed (its store); not that none served
}

// errDownloads: core.MaxDownloads are running or waiting.
var errDownloads = &UserError{Code: ErrorRateLimited, Msg: "too many files are being downloaded; fetch this one when one of them is here"}

// pull starts the download of sha for msg, or joins the one in progress.
// It ends when the file is held, when no holder serves it, when this
// machine may no longer keep it, at Close, or after core.DownloadLife.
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
				err = f.wantAfter(f.base, room, msg, sha) // none served it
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
		return nil, context.Canceled // the run is ending
	}
	f.pulls[k] = p
	return p, nil
}

// wantAfter issues the want for a file no holder served, if its author
// cannot be dialled: the fetch that asked may have returned already, and
// nothing else would ask the author.
func (f *Files) wantAfter(ctx context.Context, room, msg, sha string) error {
	c, err := f.check(ctx, room, msg, sha, "")
	if err != nil || !c.listed || c.how != "" {
		return err
	}
	if _, err = f.notHere(ctx, FetchResult{}, room, msg, sha, "", c); err != nil {
		var ue *UserError
		if errors.As(err, &ue) && ue.Code == ErrorNotShown {
			return nil // withdrawn or replaced meanwhile
		}
		return err
	}
	return nil
}

// wait waits for p until d passed or ctx ended; false if p goes on.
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

// unasked: the holder was not asked, so nothing is known of its answer.
func unasked(err error) bool {
	hb := holderBusy{}
	return busyHere(err) || errors.As(err, &hb) && hb.skipped
}

// delay records the holder's delay and returns it for this download too.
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

// dropDelays forgets the delays that are over; a holder may never be asked
// again. Each tick does it.
func (f *Files) dropDelays() {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	maps.DeleteFunc(f.later, func(_ string, t time.Time) bool { return !now.Before(t) })
}

// delayOf is what is left of the delay peer asked for.
func (f *Files) delayOf(peer string) time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return time.Until(f.later[peer])
}

// busyHere: the transfer was not started because another of this
// machine's is in progress; it may start when that one ends.
func busyHere(err error) bool {
	return errors.Is(err, errPeerBusy) || errors.Is(err, errAllBusy) || errors.Is(err, errWriting)
}

// downloadInTurn is download, asking a holder that was busy again: when a
// transfer here ends if this machine was what was busy; if the holder was,
// after busyRetry or the delay it asked for, the longer. A holder that
// answers busy is given up after core.BusyTries. It ends when this machine may no longer keep the file,
// though its turn has not come.
func (f *Files) downloadInTurn(ctx context.Context, room, msg, sha string, holders []string) (string, error) {
	refused := map[string]int{}
	next := map[string]time.Time{} // when a holder that answered busy is asked again
	for {
		var busy []string
		last := errNoHolder
		for _, p := range holders {
			if time.Now().Before(next[p]) {
				busy = append(busy, p)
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
				next[p] = time.Now().Add(max(f.busyRetry, hb.after))
			}
			if busyHere(err) || errors.Is(err, errHolderBusy) && refused[p] < core.BusyTries {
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
		select {
		// Taken after asking, or the end of the attempt just made would
		// wake it; one that ended meanwhile costs a busyRetry.
		case <-f.tr.freed():
		case <-time.After(f.busyRetry):
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
}
