package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// The long wait of `a2p2 inbox --wait` (D99). One call to the daemon waits
// at most node.MaxWait; this asks again until a message is unread or the
// time is over, so that one background command can wait for hours and wake
// the agent that started it by ending.

// inboxWaitMax is the longest --wait of inbox.
const inboxWaitMax = 7 * 24 * time.Hour

var (
	inboxTurn    = node.MaxWait    // one call's wait; tests shorten it
	waitRetry    = 2 * time.Second // between tries while the daemon does not answer
	registerTry  = 5 * time.Second // one registration attempt of a2p2 wait, within its deadline
	waitRetryFor = 2 * time.Minute // a daemon away for longer ends the wait: an upgrade takes seconds
)

// inboxWait checks inbox's --wait.
func inboxWait(sec int) (time.Duration, error) {
	if limit := int(inboxWaitMax / time.Second); sec < 0 || sec > limit {
		return 0, &localapi.Error{User: true, Msg: fmt.Sprintf("--wait takes 0 to %d seconds (7 days), not %d", limit, sec)}
	}
	return time.Duration(sec) * time.Second, nil
}

// Allow five seconds beyond the daemon's wait for the socket and the
// reply. Even a call without a wait can stall.
const waitMargin = 5 * time.Second

type rawClient interface {
	CallRaw(context.Context, string, any, any) ([]byte, error)
}

// Registration starts the daemon if needed. During the wait we only
// reconnect. A long wait sets the level in one call that is never retried.
func readInbox(ctx context.Context, cl rawClient, q localapi.InboxReq, wait time.Duration) ([]byte, localapi.InboxResp, error) {
	return readInboxRide(ctx, cl, q, wait, waitRide{})
}

// waitRide says how a read treats a daemon that stops or restarts during a
// wait (D118). The zero value: only a wait longer than one call reconnects,
// for waitRetryFor. Any: every wait reconnects (inbox --peek --wait). Forever
// as well: until the deadline, not waitRetryFor (a2p2 wait).
type waitRide struct {
	Any, Forever bool
	TextOnly     bool      // caller uses the raw buffer only as scratch space
	GroupUntil   time.Time // absolute across retries and short waits
	Features     []string  // from this registration only, nil for older daemons
}

// readInboxRide is readInbox with ride.
func readInboxRide(ctx context.Context, cl rawClient, q localapi.InboxReq, wait time.Duration, ride waitRide) ([]byte, localapi.InboxResp, error) {
	need := q.Filtered()
	// D135: registration can answer the initial feature check. Never
	// carry that answer across an outage, even within one watch.
	if need && ride.Features != nil && !supportsQuery(ride.Features, q) {
		return nil, localapi.InboxResp{}, errDaemonOlder
	}
	recheck := need && ride.Features == nil
	if wait == 0 {
		if recheck {
			if err := requireQueryFeatures(ctx, cl, q, time.Now().Add(waitMargin)); err != nil {
				return nil, localapi.InboxResp{}, err
			}
		}
		return inboxPage(ctx, cl, q, 0, time.Now().Add(waitMargin))
	}
	// A daemon that does not know these options would ignore them and show
	// unfiltered mail, so the feature is checked before the first call and
	// again after every outage, which an upgrade can be the cause of (D91).
	end := time.Now().Add(wait)
	var raw []byte
	var res localapi.InboxResp
	baseline := q.Thread != "" && q.OtherAfter == ""
	if baseline {
		// The baseline "new" is measured from is taken by a call that does
		// not wait, before the first one that does, and carried on every
		// retry: a daemon that restarts during a blocking call then cannot
		// move it past the reply being waited for.
		// Only the feature probe is retried, since it is known not to have
		// run anything. A baseline call whose answer is lost may have run, and a
		// reply may have come since: a second call would take it as the
		// baseline and hide it, so the wait says it was interrupted instead.
		var err error
		// Without Forever, an outage here ends at waitRetryFor, as later ones do.
		probeEnd := end
		if !ride.Forever {
			probeEnd = minTime(end, time.Now().Add(waitRetryFor))
		}
		probe := func() error {
			return requireQueryFeatures(ctx, cl, q, minTime(probeEnd, time.Now().Add(waitMargin)))
		}
		if recheck && ride.Any {
			err = retryUntil(ctx, probeEnd, probe)
			if err != nil && ctx.Err() == nil && unreachable(err) && !errors.As(err, new(*localapi.Error)) {
				// Retries ran out: unavailable, so exit 2 (D117).
				err = &localapi.Error{Msg: "the daemon could not be reached for the rest of the wait: " + err.Error(), Code: node.ErrorUnavailable, Retryable: true, Cause: err}
			}
		} else if recheck {
			err = probe()
		}
		if err == nil {
			// The baseline is already a complete snapshot. Keep it if
			// the deadline cuts off the next call, just like later pages.
			raw, res, err = inboxPage(ctx, cl, q, 0, minTime(end, time.Now().Add(waitMargin)))
			if err != nil && ride.Any && unreachable(err) {
				err = &localapi.Error{Msg: "interrupted while starting the thread wait, so the baseline is unknown: run the command again", Code: node.ErrorUnavailable, Retryable: true}
			}
		}
		recheck = false
		if err != nil || res.ThreadNew || res.OtherNew {
			return raw, res, err
		}
		if q.After == "" && q.ThreadAfter == "" {
			q.ThreadAfter = res.ThreadHead
		}
		q.OtherAfter = res.OtherHead
	}
	limit := end // shortened during an outage
	var levels []localapi.RoomLevel
	var change *inboxLevelChange
	var last error
	polled := false
	if need && !ride.Forever && !baseline {
		// Bound the first call even if registration answered the probe.
		// A successful thread baseline has already cleared this limit.
		limit = minTime(end, time.Now().Add(waitRetryFor))
	}
	for time.Now().Before(limit) {
		var body []byte
		var page localapi.InboxResp
		var err error
		// After a disconnect or downgrade the new daemon may not group.
		// Finish this window locally, as a legacy watcher would.
		if !ride.GroupUntil.IsZero() && (recheck || !slices.Contains(ride.Features, localapi.FeatureGroupWake)) {
			if left := time.Until(minTime(limit, ride.GroupUntil)); left > 0 {
				select {
				case <-ctx.Done():
					return nil, res, ctx.Err()
				case <-time.After(left):
				}
			}
			ride.GroupUntil = time.Time{}
			q.GroupMS = 0
		}
		// The feature is checked first, bounded by the wait's deadline, and
		// the call's duration is worked out after it returns.
		if recheck {
			if err = requireQueryFeatures(ctx, cl, q, minTime(limit, time.Now().Add(waitMargin))); err == nil {
				recheck = false
				// The outage lasts until the inbox call itself answers, not
				// until a status probe does.
			}
		}
		if err == nil {
			left := time.Until(limit)
			turn := min(inboxTurn, left)
			switch {
			case q.Level != "" && (wait > node.MaxWait || ride.Any):
				turn = 0
			case turn == left && (!polled || last != nil):
				// Leave time for one refresh before the final call.
				// A thread baseline predates the wait and may be stale.
				turn -= min(waitMargin, left/2)
			case turn < time.Millisecond:
				// The API takes whole milliseconds. Keep the last answer.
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
			body, page, err = inboxPage(ctx, cl, q, turn, limit)
		}
		if ctx.Err() != nil {
			return nil, res, ctx.Err()
		}
		// The deadline can cut off the final call. Keep the last answer.
		// A successful answer is kept whatever the clock says; only a call
		// that the deadline cut off is dropped.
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
		if !ride.Any && wait <= node.MaxWait || q.Level != "" || localapi.RefusalOf(err).Code != node.ErrorUnavailable {
			return nil, res, err
		}
		recheck = need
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
			// A daemon away for the rest of the wait: exit 2, not a failure.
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

// Keep only the first reply's levels. Everything else describes an old poll.
type inboxLevelChange struct {
	Levels json.RawMessage `json:"levels"`
}

// Re-encoding InboxResp would drop fields added by a newer daemon.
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
	var le *localapi.Error
	if q.Filtered() && errors.As(err, &le) && le.Unknown {
		err = errDaemonOlder // no inbox_wait: it would have ignored the options
	}
	if err == nil && q.WaitMark && page.Unread > 0 {
		// Older daemons ignore signal_only and return a normal preview.
		// Only a negotiated signal can omit it. Both need a commit token.
		signal := q.SignalOnly && page.SignalOnly
		if page.Mark == "" || page.Newest == nil && !signal {
			err = errDaemonOlder
		}
	}
	return raw, page, err
}

// ended reports whether an answer ends a wait: an entry that counts, or with
// a thread watch a new message there or other mail that arrived after the
// wait began.
func ended(q localapi.InboxReq, p localapi.InboxResp) bool {
	if q.Thread != "" { // old unread mail is only counted
		return p.ThreadNew || p.OtherNew
	}
	if q.WaitMark {
		return p.Unread > 0
	}
	return len(p.Entries) != 0
}

func supportsQuery(features []string, q localapi.InboxReq) bool {
	return slices.Contains(features, localapi.FeatureInboxFilters) && (!q.WaitMark || slices.Contains(features, localapi.FeatureWaitMark))
}

// requireQueryFeatures checks the connected daemon within the wait deadline.
func requireQueryFeatures(ctx context.Context, cl rawClient, q localapi.InboxReq, deadline time.Time) error {
	call, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	var st localapi.BriefStatus
	if _, err := cl.CallRaw(call, "status", localapi.StatusReq{Brief: true}, &st); err != nil {
		return err
	}
	if !supportsQuery(st.Features, q) {
		return errDaemonOlder
	}
	return nil
}

// errDaemonOlder refuses a filtered read or a thread watch on a daemon that
// would ignore the options (D117): it has no inbox_wait route.
var errDaemonOlder = &localapi.Error{User: true, Msg: "the daemon is older: restart it (run a2p2 stop, then the command again); it would ignore --after, --from, --first, --thread or the wait mark and show unfiltered or already reported mail"}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// backoff is the pause after a failed call with left to the deadline: the
// retry interval, but stopping short of the deadline by waitFinalTry; in that
// last window it retries every waitFinalPoll, so a daemon that comes back
// while there is time for a call is reached (D118).
func backoff(left time.Duration) time.Duration {
	if left > waitFinalTry {
		return max(0, min(waitRetry, left-waitFinalTry))
	}
	return max(0, min(waitRetry, waitFinalPoll, left))
}

// waitFinalPoll is the pause between attempts in the last window.
const waitFinalPoll = 100 * time.Millisecond

// retryUntil calls fn until it succeeds, fails for another reason than an
// unreachable daemon, or the deadline passes, pausing as backoff says; the
// last error is returned (setup calls of a wait, D118).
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

// unreachable reports whether err says the daemon could not be reached, and
// calling again can help.
func unreachable(err error) bool {
	var le *localapi.Error
	switch {
	case errors.Is(err, errUsage), errors.Is(err, errNoTerminal):
		return false
	case errors.As(err, &le):
		return le.Code == node.ErrorUnavailable
	}
	// A plain error: only a failed connection can pass; a home that cannot
	// be used (a regular file, no rights) never will.
	var ne *net.OpError
	return errors.As(err, &ne) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOENT) ||
		strings.Contains(err.Error(), "daemon not reachable") || strings.Contains(err.Error(), "daemon did not start")
}

// waitFinalTry is the time reserved for the last attempt.
const waitFinalTry = 500 * time.Millisecond
