package node

// Downloads that outlive the fetch that started them (PROTOCOL 10.6,
// D97): the machine runs at most one per room, message and file, a fetch
// waits for it as long as its caller said, and a later fetch joins it.
// Who is asked, and every permission, stay getFrom's.

import (
	"context"
	"errors"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// pulling is a download in progress or just ended. from and err are set
// before done is closed.
type pulling struct {
	done chan struct{}
	from string // who served it
	err  error  // the holders could not be read; not that none served
}

// pull starts the download of sha for msg, or joins the one in progress.
// It ends when the file is held, when no holder serves it, when this
// machine may no longer keep it, or after core.DownloadLife.
func (f *Files) pull(room, msg, sha, author string) *pulling {
	k := [3]string{room, msg, sha}
	f.mu.Lock()
	defer f.mu.Unlock()
	if p := f.pulls[k]; p != nil {
		return p
	}
	p := &pulling{done: make(chan struct{})}
	f.pulls[k] = p
	f.wg.Add(1)
	go func() {
		defer f.wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), core.DownloadLife)
		defer cancel()
		hs, err := f.holders(ctx, room, msg, sha, author)
		if err == nil {
			p.from, _ = f.downloadInTurn(ctx, room, msg, sha, hs)
		}
		p.err = err
		f.mu.Lock()
		delete(f.pulls, k)
		f.mu.Unlock()
		close(p.done)
	}()
	return p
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

// isBusy: the transfer was not started because another is in progress,
// here or on the machine asked, so the same holder may serve it later.
func isBusy(err error) bool {
	return errors.Is(err, errPeerBusy) || errors.Is(err, errAllBusy) || errors.Is(err, errWriting) || errors.Is(err, errHolderBusy)
}

// downloadInTurn is download, asking a holder that was busy again when a
// transfer here ends, or after core.BusyRetry. A holder that itself
// answers busy is given up after core.BusyTries.
func (f *Files) downloadInTurn(ctx context.Context, room, msg, sha string, holders []string) (string, error) {
	refused := map[string]int{}
	for {
		var busy []string
		last := errNoHolder
		for _, p := range holders {
			from, err := f.download(ctx, room, msg, sha, []string{p})
			if err == nil {
				return from, nil
			}
			last = err
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			if errors.Is(err, errHolderBusy) {
				refused[p]++
			}
			if isBusy(err) && refused[p] < core.BusyTries {
				busy = append(busy, p)
			}
		}
		if len(busy) == 0 {
			return "", last
		}
		holders = busy
		select {
		// Taken after asking, or the end of the attempt just made would
		// wake it; one that ended meanwhile costs a BusyRetry.
		case <-f.tr.freed():
		case <-time.After(core.BusyRetry):
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
}
