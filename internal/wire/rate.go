package wire

import (
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

type RateLimits struct {
	Total   time.Duration
	Window  time.Duration
	MinRate int64
	Now     func() time.Time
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

func TransferLimits() RateLimits {
	return RateLimits{Total: core.FileResponseMax, Window: core.FileRateWindow, MinRate: int64(core.FileMinRate), Now: time.Now}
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

var ErrSlow = errors.New("files: the transfer was too slow and was cut")
