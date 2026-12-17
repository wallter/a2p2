package node

import (
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

const (
	dirIn  = "in"
	dirOut = "out"
)

type transfers struct {
	mu    sync.Mutex
	max   int
	peers map[[2]string]bool
	count int
	free  chan struct{}
}

func newTransfers(max int) *transfers {
	return &transfers{max: max, peers: map[[2]string]bool{}, free: make(chan struct{})}
}

var (
	errPeerBusy = errors.New("files: a transfer with this peer in this direction is in progress")
	errAllBusy  = errors.New("files: the machine's file transfers are all in use")

	errHolderBusy = errors.New("files: the machine asked is busy")
)

type holderBusy struct {
	after   time.Duration
	skipped bool
}

func (holderBusy) Error() string        { return errHolderBusy.Error() }
func (holderBusy) Is(target error) bool { return target == errHolderBusy }

type localError struct{ error }

func (e localError) Unwrap() error { return e.error }

func isLocal(err error) bool { return errors.As(err, new(localError)) }

func ofStore(err error) error {
	for _, answer := range []error{nil, store.ErrNotFound, store.ErrNoSpace, store.ErrBadBytes, store.ErrStale} {
		if errors.Is(err, answer) {
			return err
		}
	}
	return localError{err}
}

type localWriter struct{ w io.Writer }

func (l localWriter) Write(b []byte) (int, error) {
	n, err := l.w.Write(b)
	return n, ofStore(err)
}

func (t *transfers) freed() <-chan struct{} {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.free
}

func (t *transfers) take(peer, dir string) (func(), error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	k := [2]string{peer, dir}
	switch {
	case t.peers[k]:
		return nil, errPeerBusy
	case t.count >= t.max:
		return nil, errAllBusy
	}
	t.peers[k] = true
	t.count++
	var once sync.Once
	return func() {
		once.Do(func() {
			t.mu.Lock()
			defer t.mu.Unlock()
			delete(t.peers, k)
			t.count--
			close(t.free)
			t.free = make(chan struct{})
		})
	}, nil
}

var ErrSlow = errors.New("files: the transfer was too slow and was cut")

var (
	fileResponseMax = core.FileResponseMax
	fileRateWindow  = core.FileRateWindow
	fileMinRate     = int64(core.FileMinRate)
)

type RateLimits struct {
	Total   time.Duration
	Window  time.Duration
	MinRate int64
	Now     func() time.Time
}

func TransferLimits() RateLimits {
	return RateLimits{Total: fileResponseMax, Window: fileRateWindow, MinRate: fileMinRate, Now: time.Now}
}

type RateReader struct {
	r     io.Reader
	l     RateLimits
	start time.Time
	moved atomic.Int64
	slow  atomic.Bool
}

func LimitRate(r io.Reader, l RateLimits) *RateReader {
	if l.Now == nil {
		l.Now = time.Now
	}
	return &RateReader{r: r, l: l, start: l.Now()}
}

func (r *RateReader) Read(p []byte) (int, error) {
	if r.slow.Load() || r.l.Now().Sub(r.start) > r.l.Total {
		r.slow.Store(true)
		return 0, ErrSlow
	}
	n, err := r.r.Read(p)
	r.moved.Add(int64(n))
	return n, err
}

func (r *RateReader) Slow() bool { return r.slow.Load() }

func (r *RateReader) Watch(cancel func()) (stop func()) {
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(r.l.Window)
		defer t.Stop()
		var last int64
		for {
			select {
			case <-done:
				return
			case <-t.C:
				now := r.moved.Load()
				if float64(now-last) < float64(r.l.MinRate)*r.l.Window.Seconds() || r.l.Now().Sub(r.start) > r.l.Total {
					r.slow.Store(true)
					cancel()
					return
				}
				last = now
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(done) }) }
}
