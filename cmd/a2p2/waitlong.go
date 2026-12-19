package main

import (
	"bytes"
	"context"
	"encoding/json"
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

var (
	inboxTurn    = node.MaxWait
	waitRetry    = 2 * time.Second
	registerTry  = 5 * time.Second
	waitRetryFor = 2 * time.Minute
	waitRetryCap = 30 * time.Second
)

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
	Any, Forever bool
	NoRetry      bool
	TextOnly     bool
	GroupUntil   time.Time
	Features     []string
}

func readInboxRide(ctx context.Context, cl rawClient, q localapi.InboxReq, wait time.Duration, ride waitRide) ([]byte, localapi.InboxResp, error) {
	need := q.Filtered()
	required := q.Needs()
	if !ride.GroupUntil.IsZero() {
		required = append(required, localapi.FeatureGroupWake)
	}
	if err := localapi.RequireFeatures(ride.Features, required...); err != nil {
		return nil, localapi.InboxResp{}, err
	}
	if wait == 0 {
		return inboxPage(ctx, cl, q, 0, time.Now().Add(waitMargin))
	}

	end := time.Now().Add(wait)
	var raw []byte
	var res localapi.InboxResp
	baseline := q.Thread != "" && q.OtherAfter == ""
	if baseline {

		var err error
		raw, res, err = inboxPage(ctx, cl, q, 0, minTime(end, time.Now().Add(waitMargin)))
		if err != nil && ride.Any && unreachable(err) {
			err = &localapi.Error{Msg: "interrupted while starting the thread wait, so the baseline is unknown: run the command again", Code: node.ErrorUnavailable, Retryable: true}
		}
		if err != nil || res.ThreadNew || res.OtherNew {
			return raw, res, err
		}
		if q.After == "" && q.ThreadAfter == "" {
			q.ThreadAfter = res.ThreadHead
		}
		q.OtherAfter = res.OtherHead
	}
	limit := end
	var levels []localapi.RoomLevel
	var change *inboxLevelChange
	var last error
	polled := false
	if need && !ride.Forever && !baseline {

		limit = minTime(end, time.Now().Add(waitRetryFor))
	}
	for time.Now().Before(limit) {
		left := time.Until(limit)
		turn := min(inboxTurn, left)
		switch {
		case q.Level != "" && (wait > node.MaxWait || ride.Any):
			turn = 0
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
		body, page, err := inboxPage(ctx, cl, q, turn, limit)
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
			if q.Level != "" {
				levels, q.Level = page.Levels, ""
				if !ride.TextOnly && levels != nil {
					change = new(inboxLevelChange)
					if err := json.Unmarshal(body, change); err != nil {
						return nil, res, err
					}
				}
			}
			limit = end
			continue
		}
		if ride.NoRetry || !ride.Any && wait <= node.MaxWait || q.Level != "" || localapi.RefusalOf(err).Code != node.ErrorUnavailable {
			return nil, res, err
		}
		if last == nil && !ride.Forever {
			if until := time.Now().Add(waitRetryFor); until.Before(end) {
				limit = until
			}
		}
		last = err
		select {
		case <-ctx.Done():
			return nil, res, ctx.Err()
		case <-time.After(backoff(time.Until(limit))):
		}
	}
	if last != nil {
		if limit.Before(end) && !ride.Forever {
			last = fmt.Errorf("the daemon has not answered for %s: %w", waitRetryFor, last)
		}
		if localapi.RefusalOf(last).Code == node.ErrorUnavailable && !errors.As(last, new(*localapi.Error)) {

			last = &localapi.Error{Msg: last.Error(), Code: node.ErrorUnavailable, Retryable: true, Cause: last}
		}
		return nil, res, last
	}
	if levels == nil {
		return raw, res, nil
	}
	res.Levels = levels
	if ride.TextOnly {
		return raw[:0], res, nil
	}
	merged, err := change.merge(raw)
	return merged, res, err
}

type inboxLevelChange struct {
	Levels json.RawMessage `json:"levels"`
}

func (change inboxLevelChange) merge(raw []byte) ([]byte, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	if fields == nil {
		return nil, errors.New("null inbox page after level change")
	}
	fields["levels"] = change.Levels
	buf := bytes.NewBuffer(raw[:0])
	err := newJSONEncoder(buf).Encode(fields)
	return buf.Bytes(), err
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

func backoff(left time.Duration) time.Duration {
	if left > waitFinalTry {
		return max(0, min(waitRetry, left-waitFinalTry))
	}
	return max(0, min(waitRetry, waitFinalPoll, left))
}

const waitFinalPoll = 100 * time.Millisecond

func retryUntil(ctx context.Context, deadline time.Time, fn func() error) error {
	for {
		err := fn()
		if err == nil || ctx.Err() != nil || !unreachable(err) || !time.Now().Before(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff(time.Until(deadline))):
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
