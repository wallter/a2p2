package peer

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/wire"
)

const pathPullV3 = "/p/v3/pull"

var (
	maxPullBody     int64 = wire.MaxRequestBytes
	maxPullResp     int64 = wire.MaxResponseBytes
	pullTimeout           = 30 * time.Second
	pullSlack             = 30 * time.Second
	pullRatePerSec        = 20.0
	pullRateBurst         = 40.0
	pullConcurrent        = 8 // requesters aim at 3 (node.PullBudgetSlots)
	pullTLSTimeout        = 5 * time.Second
	pullIdleTimeout       = 120 * time.Second
	pullPingSend          = 10 * time.Second
	pullPingTimeout       = 5 * time.Second

	pullDialRate      = 2.0
	pullDialBurst     = 8.0
	pullPeerDialRate  = 0.5
	pullPeerDialBurst = 4.0
)

type PullHandler interface {
	Serve(ctx context.Context, from string, q *wire.PullRequest) (*wire.PullResponse, error)
}

type pullServer struct {
	h PullHandler

	lim, strangers *pullLimiter

	closing context.Context
	mu      sync.Mutex

	busy map[string]int

	noted map[string]time.Time
	now   func() time.Time
}

const refusalLogEvery = time.Hour

const maxNoted = 1024

func (s *pullServer) noteRefused(from string) {
	now := time.Now
	if s.now != nil {
		now = s.now
	}
	s.mu.Lock()
	if s.noted == nil {
		s.noted = map[string]time.Time{}
	}
	last, seen := s.noted[from]
	t := now()
	if seen && t.Sub(last) < refusalLogEvery {
		s.mu.Unlock()
		return
	}
	if !seen && len(s.noted) >= maxNoted {
		for k, v := range s.noted {
			if t.Sub(v) >= refusalLogEvery {
				delete(s.noted, k)
			}
		}
		if len(s.noted) >= maxNoted {
			s.mu.Unlock()
			return
		}
	}
	s.noted[from] = t
	s.mu.Unlock()
	slog.Info("pull refused: not a member of the room asked for", "peer", from[:min(len(from), 12)])
}

func newPullServer(closing context.Context, h PullHandler) *pullServer {
	return &pullServer{h: h, lim: newPullLimiter(pullRatePerSec, pullRateBurst),
		strangers: newPullLimiter(pullRatePerSec, pullRateBurst), closing: closing, busy: map[string]int{}}
}

func (s *pullServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	from := requestNode(r)

	if r.ContentLength > maxPullBody {
		pullRefuse(w, &wire.PullError{Status: http.StatusRequestEntityTooLarge, Code: wire.CodeTooLarge})
		return
	}
	lim := s.lim
	if strangerRequest(r) {
		lim = s.strangers
	}
	if ok, wait := lim.take(from); !ok {
		pullRefuse(w, &wire.PullError{Status: http.StatusTooManyRequests, Code: wire.CodeRateLimited, RetryAfter: wait})
		return
	}

	if !s.enter(from) {
		pullRefuse(w, &wire.PullError{Status: http.StatusTooManyRequests, Code: wire.CodeRateLimited,
			Detail: "concurrent", RetryAfter: time.Second})
		return
	}
	var once sync.Once
	leave := func() { once.Do(func() { s.leave(from) }) }
	defer leave()

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPullBody))
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			pullRefuse(w, &wire.PullError{Status: http.StatusRequestEntityTooLarge, Code: wire.CodeTooLarge})
		} else {
			pullRefuse(w, &wire.PullError{Status: http.StatusBadRequest, Code: wire.CodeBadRequest, Detail: "body"})
		}
		return
	}
	q, perr := wire.DecodePullRequest(body)
	if perr != nil {
		pullRefuse(w, perr)
		return
	}
	q.Date = dateOf(r.Header)

	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(time.Duration(q.WaitMS)*time.Millisecond + pullSlack)); err != nil {
		pullRefuse(w, &wire.PullError{Status: http.StatusServiceUnavailable, Code: wire.CodeUnavailable})
		return
	}
	ctx, cancel := context.WithCancel(wire.WithHoldNotice(r.Context(), leave))
	defer cancel()
	defer context.AfterFunc(s.closing, cancel)()

	resp, err := s.h.Serve(wire.WithSource(ctx, r.RemoteAddr), from, q)

	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		var pe *wire.PullError
		switch {
		case errors.As(err, &pe):
			if pe.Code == wire.CodeNotMember {
				s.noteRefused(from)
			}
		case s.closing.Err() != nil:
			pe = &wire.PullError{Status: http.StatusServiceUnavailable, Code: wire.CodeUnavailable, Detail: "closing"}
		default:
			pe = &wire.PullError{Status: http.StatusServiceUnavailable, Code: wire.CodeUnavailable}
		}
		pullRefuse(w, pe)
		return
	}
	b, err := json.Marshal(resp)
	if err != nil || int64(len(b)) > maxPullResp {
		pullRefuse(w, &wire.PullError{Status: http.StatusServiceUnavailable, Code: wire.CodeUnavailable})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
}

func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func (s *pullServer) enter(from string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy[from] >= pullConcurrent {
		return false
	}
	s.busy[from]++
	return true
}

func (s *pullServer) leave(from string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy[from]--; s.busy[from] <= 0 {
		delete(s.busy, from)
	}
}

func pullRefuse(w http.ResponseWriter, e *wire.PullError) {
	w.Header().Set("Content-Type", "application/json")
	if e.Status == http.StatusTooManyRequests || e.Status == http.StatusServiceUnavailable {
		w.Header().Set("Retry-After", strconv.Itoa(retrySeconds(e.RetryAfter)))
	}
	w.WriteHeader(e.Status)
	_, _ = w.Write(wire.PullErrorBody(e))
}

func retrySeconds(d time.Duration) int {
	return max(1, int(math.Ceil(d.Seconds())))
}

type pullLimiter struct {
	mu          sync.Mutex
	now         func() time.Time
	rate, burst float64
	m           map[string]*bucket
}

func newPullLimiter(rate, burst float64) *pullLimiter {
	return &pullLimiter{now: time.Now, rate: rate, burst: burst, m: map[string]*bucket{}}
}

func (l *pullLimiter) take(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b := l.m[key]
	if b == nil {
		if len(l.m) >= rateMaxKeys {
			for k, o := range l.m {
				if o.tokens+now.Sub(o.last).Seconds()*l.rate >= l.burst {
					delete(l.m, k)
				}
			}
		}
		if len(l.m) >= rateMaxKeys {
			return false, time.Second
		}
		b = &bucket{tokens: l.burst, last: now}
		l.m[key] = b
	}
	b.tokens = min(l.burst, b.tokens+now.Sub(b.last).Seconds()*l.rate)
	b.last = now
	if b.tokens < 1 {
		return false, time.Duration((1 - b.tokens) / l.rate * float64(time.Second))
	}
	b.tokens--
	return true, 0
}

func (l *pullLimiter) give(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if b := l.m[key]; b != nil {
		b.tokens = min(l.burst, b.tokens+1)
	}
}
