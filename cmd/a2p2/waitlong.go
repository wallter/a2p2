package main

import (
	"context"
	"errors"
	"fmt"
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
	waitRetryFor = 2 * time.Minute // a daemon away for longer ends the wait: an upgrade takes seconds
)

// inboxWait checks inbox's --wait.
func inboxWait(sec int) (time.Duration, error) {
	if limit := int(inboxWaitMax / time.Second); sec < 0 || sec > limit {
		return 0, &localapi.Error{User: true, Msg: fmt.Sprintf("--wait takes 0 to %d seconds (7 days), not %d", limit, sec)}
	}
	return time.Duration(sec) * time.Second, nil
}

// readInbox makes the inbox call q and repeats it until it has entries or
// wait is over. It starts no daemon: one that stops is waited for, for
// waitRetryFor, and then its error is returned. With wait 0 it is one call.
func readInbox(ctx context.Context, cl *localapi.Client, q localapi.InboxReq, wait time.Duration) ([]byte, localapi.InboxResp, error) {
	end := time.Now().Add(wait)
	var away time.Time // since when the daemon has not answered
	for {
		var res localapi.InboxResp
		q.WaitMS = max(0, min(time.Until(end), inboxTurn)).Milliseconds()
		raw, err := cl.CallRaw(ctx, "inbox", q, &res)
		switch {
		case err == nil:
			if len(res.Entries) > 0 || !time.Now().Before(end) {
				return raw, res, nil
			}
			away = time.Time{}
			q.Level = "" // set by the first call
			continue
		case wait <= node.MaxWait || ctx.Err() != nil || errors.As(err, new(*localapi.Error)) || localapi.IsVersion(err):
			return nil, res, err
		}
		if away.IsZero() {
			away = time.Now()
		}
		if time.Since(away) >= waitRetryFor {
			return nil, res, fmt.Errorf("the daemon has not answered for %s: %w", waitRetryFor, err)
		}
		select {
		case <-ctx.Done():
			return nil, res, ctx.Err()
		case <-time.After(waitRetry):
		}
	}
}
