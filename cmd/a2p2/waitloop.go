// The one loop of everything that waits for an agent's mail.

package main

import (
	"cmp"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"syscall"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

const waitMargin = 5 * time.Second // of a call, over what the daemon may take

// waitPace is how long one call of a waiting command lasts and how it retries.
// gone is how long a start may find the daemon away. The zero value is the pace
// the program runs at; a test sets only what it has to shorten. settle is only
// the wake hook's.
type waitPace struct {
	turn, retry, gone, retryCap, settle time.Duration
}

func (p waitPace) filled() waitPace {
	p.turn = cmp.Or(p.turn, node.MaxWait)
	p.retry = cmp.Or(p.retry, 2*time.Second)
	p.gone = cmp.Or(p.gone, 10*time.Second) // more than a restart or an upgrade takes
	p.retryCap = cmp.Or(p.retryCap, 30*time.Second)
	p.settle = cmp.Or(p.settle, settleDefault*time.Second)
	return p
}

// mailWait is one listener: the calls it makes until there is mail.
type mailWait struct {
	cl    *localapi.Client
	q     localapi.MailReq
	until time.Time // zero: without limit
	pace  waitPace
	home  string
	away  int // calls in a row that found no daemon
	calls int
}

// next waits for mail through outages of the daemon. It starts one that crashed,
// but none that was stopped, since a person may have done that. It ends with
// errWaitRanOut when the time is up, or errDaemonGone if the daemon was away then.
func (w *mailWait) next(ctx context.Context) (last localapi.MailResp, _ []byte, _ error) {
	for {
		turn, final := w.pace.filled().turn, false
		if !w.until.IsZero() {
			left := time.Until(w.until)
			if left < time.Millisecond {
				if w.away > 0 {
					return localapi.MailResp{}, nil, errDaemonGone
				}
				return last, nil, errWaitRanOut
			}
			final = left <= turn
			turn = min(turn, left)
		}
		q := w.q
		q.WaitMS = max(1, turn.Milliseconds())
		listen := *w.q.Listen
		listen.Again = !final
		q.Listen = &listen
		var res localapi.MailResp
		settle := time.Duration(q.SettleMS) * time.Millisecond
		call, cancel := context.WithTimeout(ctx, turn+node.LongestSettle(settle, q.Signal || q.Hook)+waitMargin)
		raw, err := w.cl.CallRaw(call, "wait", q, &res)
		cancel()
		w.calls++
		switch {
		case ctx.Err() != nil:
			return res, nil, ctx.Err()
		case err == nil:
			w.away, w.q.Confirm = 0, false
			if res.Unread > 0 || res.Replaced {
				return res, raw, nil
			}
			last = res
		case localapi.RefusalOf(err).Code != node.ErrorUnavailable:
			return res, nil, err
		case w.crashed(err):
			w.pause(ctx) // in which a service starts its own daemon again
			if _, err := connectDaemon(ctx, w.home); err != nil {
				return res, nil, cmp.Or(ctx.Err(), err)
			}
		default:
			w.pause(ctx)
		}
	}
}

// crashed says that the daemon was killed: its socket is there and refuses, twice
// in a row. One that was stopped takes its socket with it.
func (w *mailWait) crashed(err error) bool {
	var dial *net.OpError
	return w.away > 0 && errors.As(err, &dial) && dial.Op == "dial" && daemon.Crashed(w.home)
}

// pause waits before the next try, longer after each, but not past the end.
func (w *mailWait) pause(ctx context.Context) {
	pace := w.pace.filled()
	d := min(pace.retry<<min(w.away, 10), pace.retryCap)
	if !w.until.IsZero() {
		d = min(d, max(0, time.Until(w.until)))
	}
	w.away++
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

const reportFor = 2 * time.Second

// reported tells the daemon that the agent got this mail, or a signal of it. It
// is not stopped by a signal: what was printed must not be printed again.
func (w *mailWait) reported(entries []localapi.SeenEntry, signal bool) error {
	return w.report(localapi.ReportedReq{Entries: entries, Signal: signal})
}

func (w *mailWait) report(req localapi.ReportedReq) error {
	ctx, cancel := context.WithTimeout(context.Background(), reportFor)
	defer cancel()
	req.Agent, req.Session = w.q.Agent, w.q.Session
	err := w.cl.Call(ctx, "reported", req, nil)
	if err != nil && unreachable(err) {
		time.Sleep(min(reportFor/20, w.pace.filled().retry))
		err = w.cl.Call(ctx, "reported", req, nil)
	}
	return err
}

// unreachable reports whether no daemon answered, or one that is on its way.
func unreachable(err error) bool {
	var le *localapi.Error
	switch {
	case errors.Is(err, errUsage), errors.Is(err, errNoTerminal):
		return false
	case errors.As(err, &le):
		return le.Code == node.ErrorUnavailable
	}
	var ne *net.OpError
	return errors.As(err, &ne) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOENT) ||
		strings.Contains(err.Error(), "daemon not reachable") || strings.Contains(err.Error(), "daemon did not start")
}
