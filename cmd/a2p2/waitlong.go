package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"syscall"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

const inboxWaitMax = 7 * 24 * time.Hour

func inboxWait(sec int) (time.Duration, error) {
	if limit := int(inboxWaitMax / time.Second); sec < 0 || sec > limit {
		return 0, &localapi.Error{User: true, Msg: fmt.Sprintf("--wait takes 0 to %d seconds (7 days), not %d", limit, sec)}
	}
	return time.Duration(sec) * time.Second, nil
}

const waitMargin = 5 * time.Second

type rawClient interface {
	CallRaw(context.Context, string, any, any) ([]byte, error)
}

type waitRide struct {
	NoRetry    bool
	GroupUntil time.Time
	Features   []string
	pace       waitPace
}

var errNoBaseline = errors.New("the thread wait has no baseline")

// readInboxRide reads the inbox, waiting up to wait. It rides out a daemon
// that is away; cl, a versionGuard, decides when that has lasted too long.
func readInboxRide(ctx context.Context, cl rawClient, q localapi.InboxReq, wait time.Duration, ride waitRide) ([]byte, localapi.InboxResp, error) {
	required := q.Needs()
	if !ride.GroupUntil.IsZero() {
		required = append(required, localapi.FeatureGroupWake)
	}
	if err := localapi.RequireFeatures(ride.Features, required...); err != nil {
		return nil, localapi.InboxResp{}, err
	}
	pace := ride.pace.filled()
	if wait == 0 {
		return inboxPage(ctx, cl, q, 0, time.Now().Add(waitMargin))
	}

	end := time.Now().Add(wait)
	listen := localapi.ListenReq{Kind: node.ListenInbox, Since: time.Now()}
	if q.Listen != nil {
		listen = *q.Listen
	}
	if listen.Until.IsZero() {
		listen.Until = end
	}
	q.Listen = nil
	var raw []byte
	var res localapi.InboxResp
	baseline := q.Thread != "" && q.OtherAfter == ""
	if baseline {

		var err error
		raw, res, err = inboxPage(ctx, cl, q, 0, minTime(end, time.Now().Add(waitMargin)))
		if err != nil && unreachable(err) {
			err = &localapi.Error{Msg: "interrupted while starting the thread wait, so the baseline is unknown: run the command again", Code: node.ErrorUnavailable, Retryable: true, Cause: errNoBaseline}
		}
		if err != nil || res.ThreadNew || res.OtherNew {
			return raw, res, err
		}
		if q.After == "" && q.ThreadAfter == "" {
			q.ThreadAfter = res.ThreadHead
		}
		q.OtherAfter = res.OtherHead
	}
	var last error
	polled := false
	for time.Now().Before(end) {
		left := time.Until(end)
		turn := min(pace.turn, left)
		switch {
		case turn == left && (!polled || last != nil):

			turn -= min(waitMargin, left/2)
		case turn < time.Millisecond:

			select {
			case <-ctx.Done():
				return nil, res, ctx.Err()
			case <-time.After(left):
			}
			continue
		}
		if !ride.GroupUntil.IsZero() {
			q.GroupMS = max(0, time.Until(ride.GroupUntil).Milliseconds())
		}
		listen.Again = listen.Kind == node.ListenWatch || turn < left
		q.Listen = &listen
		body, page, err := inboxPage(ctx, cl, q, turn, end)
		if ctx.Err() != nil {
			return nil, res, ctx.Err()
		}

		if !time.Now().Before(end) && errors.Is(err, context.DeadlineExceeded) {
			if raw == nil && last == nil {
				last = context.DeadlineExceeded
			}
			break
		}
		if err == nil {
			polled = true
			raw, res, last = body, page, nil
			if ended(q, res) {
				break
			}
			continue
		}
		if ride.NoRetry || localapi.RefusalOf(err).Code != node.ErrorUnavailable {
			return nil, res, err
		}
		last = err
		select {
		case <-ctx.Done():
			return nil, res, ctx.Err()
		case <-time.After(pace.backoff(time.Until(end))):
		}
	}
	if last != nil {
		if localapi.RefusalOf(last).Code == node.ErrorUnavailable && !errors.As(last, new(*localapi.Error)) {

			last = &localapi.Error{Msg: last.Error(), Code: node.ErrorUnavailable, Retryable: true, Cause: last}
		}
		return nil, res, last
	}
	return raw, res, nil
}

func inboxPage(ctx context.Context, cl rawClient, q localapi.InboxReq, turn time.Duration, limit time.Time) ([]byte, localapi.InboxResp, error) {
	q.WaitMS = turn.Milliseconds()
	timeout := time.Duration(q.WaitMS)*time.Millisecond + waitMargin
	if end := time.Now().Add(timeout); end.Before(limit) {
		limit = end
	}
	call, cancel := context.WithDeadline(ctx, limit)
	defer cancel()
	var page localapi.InboxResp
	raw, err := cl.CallRaw(call, q.InboxRoute(), q, &page)
	if err == nil && q.WaitMark && page.Unread > 0 {
		signal := q.SignalOnly && page.SignalOnly
		if page.Mark == "" || page.Newest == nil && !signal {
			err = &localapi.Error{User: true, Code: node.ErrorVersion, Msg: "the daemon reported unread mail without a report token or preview: restart it (run a2p2 stop, then the command again)"}
		}
	}
	return raw, page, err
}

func ended(q localapi.InboxReq, p localapi.InboxResp) bool {
	if q.Thread != "" {
		return p.ThreadNew || p.OtherNew
	}
	if q.WaitMark {
		return p.Unread > 0
	}
	return len(p.Entries) != 0
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (p waitPace) backoff(left time.Duration) time.Duration {
	retry := p.filled().retry
	if left > waitFinalTry {
		return max(0, min(retry, left-waitFinalTry))
	}
	return max(0, min(retry, waitFinalPoll, left))
}

const waitFinalPoll = 100 * time.Millisecond

func (p waitPace) retryUntil(ctx context.Context, deadline time.Time, fn func() error) error {
	for {
		err := fn()
		if err == nil || ctx.Err() != nil || !unreachable(err) || !time.Now().Before(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(p.backoff(time.Until(deadline))):
		}
	}
}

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

const waitFinalTry = 500 * time.Millisecond
