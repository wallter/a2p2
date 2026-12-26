package mailwait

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

// DefaultSettle joins what a sender splits over several messages.
const DefaultSettle = 2 * time.Second

// Pace is how long one call of a waiting command lasts (Turn) and how it
// retries. Gone is how long a start may find the daemon away. Settle is only the
// wake hook's. The zero value is the pace the program runs at; a test sets only
// what it has to shorten.
type Pace struct {
	Turn, Retry, Gone, RetryCap, Settle time.Duration
}

// Filled is p with the pace of the program where p says nothing.
func (p Pace) Filled() Pace {
	p.Turn = cmp.Or(p.Turn, node.MaxWait)
	p.Retry = cmp.Or(p.Retry, 2*time.Second)
	p.Gone = cmp.Or(p.Gone, 10*time.Second) // more than a restart or an upgrade takes
	p.RetryCap = cmp.Or(p.RetryCap, 30*time.Second)
	p.Settle = cmp.Or(p.Settle, DefaultSettle)
	return p
}

var (
	// ErrRanOut ends a wait whose time is up.
	ErrRanOut = errors.New("the wait ran out")
	// ErrDaemonGone ends a wait whose time ran out while the daemon was away.
	ErrDaemonGone = &localapi.Error{Code: node.ErrorUnavailable, Msg: "the time is up and the a2p2 daemon is away. If nobody stopped it on purpose, run the command again: it starts the daemon"}
)

// Wait is one listener: the calls it makes until there is mail.
type Wait struct {
	Client *localapi.Client
	Req    localapi.MailReq // with Listen
	Until  time.Time        // zero: without limit
	Pace   Pace
	Home   string
	// Start starts the daemon of Home after a crash.
	Start func(ctx context.Context, home string) (*localapi.Client, error)

	Calls int // made so far

	away int // calls in a row that found no daemon
}

// Next waits for mail through outages of the daemon. It starts one that crashed,
// but none that was stopped, since a person may have done that. It ends with
// ErrRanOut when the time is up, or ErrDaemonGone if the daemon was away then.
func (w *Wait) Next(ctx context.Context) (last localapi.MailResp, _ []byte, _ error) {
	for {
		turn, final := w.Pace.Filled().Turn, false
		if !w.Until.IsZero() {
			left := time.Until(w.Until)
			if left < time.Millisecond {
				if w.away > 0 {
					return localapi.MailResp{}, nil, ErrDaemonGone
				}
				return last, nil, ErrRanOut
			}
			final = left <= turn
			turn = min(turn, left)
		}
		q := w.Req
		q.WaitMS = max(1, turn.Milliseconds())
		listen := *w.Req.Listen
		listen.Again = !final
		q.Listen = &listen
		var res localapi.MailResp
		settle := time.Duration(q.SettleMS) * time.Millisecond
		call, cancel := context.WithTimeout(ctx, turn+node.LongestSettle(settle, q.Signal || q.Hook)+waitMargin)
		raw, err := w.Client.CallRaw(call, "wait", q, &res)
		cancel()
		w.Calls++
		switch {
		case ctx.Err() != nil:
			return res, nil, ctx.Err()
		case err == nil:
			w.away, w.Req.Confirm = 0, false
			if res.Unread > 0 || res.Replaced {
				return res, raw, nil
			}
			last = res
		case localapi.RefusalOf(err).Code != node.ErrorUnavailable:
			return res, nil, err
		case w.crashed(err):
			w.Pause(ctx) // in which a service starts its own daemon again
			if _, err := w.Start(ctx, w.Home); err != nil {
				return res, nil, cmp.Or(ctx.Err(), err)
			}
		default:
			w.Pause(ctx)
		}
	}
}

// crashed says that the daemon was killed: its socket is there and refuses, twice
// in a row. One that was stopped takes its socket with it.
func (w *Wait) crashed(err error) bool {
	var dial *net.OpError
	return w.away > 0 && errors.As(err, &dial) && dial.Op == "dial" && daemon.Crashed(w.Home)
}

// Pause waits before the next try, longer after each, but not past the end.
func (w *Wait) Pause(ctx context.Context) {
	pace := w.Pace.Filled()
	d := min(pace.Retry<<min(w.away, 10), pace.RetryCap)
	if !w.Until.IsZero() {
		d = min(d, max(0, time.Until(w.Until)))
	}
	w.away++
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

const reportFor = 2 * time.Second

// Report tells the daemon that the agent got this mail, or a signal of it. It
// is not stopped by a signal: what was printed must not be printed again. The
// agent and the session are those of the wait.
func (w *Wait) Report(req localapi.ReportedReq) error {
	ctx, cancel := context.WithTimeout(context.Background(), reportFor)
	defer cancel()
	req.Agent, req.Session = w.Req.Agent, w.Req.Session
	err := w.Client.Call(ctx, "reported", req, nil)
	if err != nil && Away(err) {
		time.Sleep(min(reportFor/20, w.Pace.Filled().Retry))
		err = w.Client.Call(ctx, "reported", req, nil)
	}
	return err
}

// Away reports whether no daemon answered, or one that is on its way: it is
// worth trying again.
func Away(err error) bool {
	var le *localapi.Error
	if errors.As(err, &le) {
		return le.Code == node.ErrorUnavailable
	}
	var ne *net.OpError
	return errors.As(err, &ne) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOENT) ||
		strings.Contains(err.Error(), "daemon not reachable") || strings.Contains(err.Error(), "daemon did not start")
}
