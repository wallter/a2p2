package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

const (
	settlePollMax = time.Second

	settleReserve = 100 * time.Millisecond
)

type wakeOpts struct {
	q       localapi.InboxReq
	waitFor time.Duration
	print   bool
	watch   bool
	settle  time.Duration
}

type burst struct {
	unread int
	toYou  int
	newest localapi.Entry
	oldest string
	mark   string
}

func (c *cmd) wakeLoop(o wakeOpts) error {
	guard := &versionGuard{}
	if !o.watch {
		guard.gone = c.pace.filled().gone
	}
	if o.watch && !c.noSignals {
		ctx, stop := signal.NotifyContext(c.ctx, syscall.SIGHUP)
		defer stop()
		c.ctx = ctx
	}
	down := outage{errOut: c.stderr(), pace: c.pace}
	for {
		err := c.wakeRound(o, guard, &down)
		var out *outputError
		switch {
		case !o.watch:
			return guard.ended(c.ctx, err)
		case errors.As(err, &out), errors.Is(err, errDaemonUpgraded):
			return err
		case err == nil, errors.Is(err, errWaitRanOut):
			down.settled()
		case c.ctx.Err() != nil:
			return nil
		case localapi.RefusalOf(err).Code == node.ErrorUnavailable:
			if !down.pause(c.ctx, err) {
				return nil
			}
		default:
			return err
		}
	}
}

func (c *cmd) wakeRound(o wakeOpts, guard *versionGuard, down *outage) error {
	deadline := time.Now().Add(o.waitFor)
	tryEnd, retryEnd := deadline, minTime(deadline, time.Now().Add(c.pace.filled().gone))
	if o.watch {
		tryEnd = minTime(deadline, time.Now().Add(c.pace.filled().retry))
		retryEnd = tryEnd
	}
	registration, cl, err := c.connectWait(tryEnd, retryEnd)
	if err != nil {
		return err
	}
	guard.cl = cl
	if err := guard.check(c.ctx); err != nil {
		return err
	}
	down.recovered()
	me := registration.ID
	label := strings.SplitN(me, "@", 2)[0]
	q := o.q
	q.Agent = me
	ride := waitRide{NoRetry: o.watch, Features: registration.Features, pace: c.pace}
	if o.settle > 0 {
		if err := localapi.RequireFeatures(ride.Features, localapi.FeatureInboxSnapshot); err != nil {
			return err
		}
	}
	// What was unread before this wait, for one that prints after a settle.
	var held unreadSet
	if o.print && !o.watch && o.settle > 0 && o.waitFor > 0 {
		ctx, cancel := context.WithDeadline(c.ctx, deadline)
		held, err = c.unreadNow(ctx, o, guard, peekReq(q, me), ride, deadline)
		cancel()
		if err != nil {
			return err
		}
	}
	for {
		var res localapi.InboxResp
		if left := time.Until(deadline); left > 0 {
			if _, res, err = readInboxRide(c.ctx, guard, q, left, ride); err != nil {
				return c.rideError(err)
			}
		}
		if res.Unread <= 0 || res.Newest == nil {
			return c.noMail(o, label)
		}
		b := burst{unread: res.Unread, toYou: res.ToYou, newest: *res.Newest, oldest: res.Oldest, mark: res.Mark}
		if o.settle > 0 {
			woke := b.newest.Key
			if b, err = c.settleBurst(o, guard, q, ride, me, deadline, b); err != nil {
				return err
			}
			// The mail was read or reported while the burst settled: a wake
			// now would be for nothing, so the wait goes on (D189). Only
			// --print still has text to give: mail of this wait that is
			// reported but unread.
			if b.unread == 0 {
				if held != nil {
					arrived, err := c.arrivedUnread(o, guard, peekReq(q, me), ride, held, woke, deadline)
					if err != nil {
						return err
					}
					if arrived {
						return c.printUnread(o, guard, ride, me, label)
					}
				}
				continue
			}
		}
		err = c.report(o, guard, ride, me, label, b)
		if err == nil {
			commitMark(cl, me, b.mark)
		}
		return err
	}
}

// peekReq reads the unread listing that the wait selects, leaving no trace.
func peekReq(q localapi.InboxReq, me string) localapi.InboxReq {
	return localapi.InboxReq{Agent: me, Room: q.Room, Rooms: q.Rooms, From: q.From, First: q.First, NotFrom: q.NotFrom, NotFirst: q.NotFirst, Limit: node.MaxInboxLimit, Snapshot: true}
}

func (c *cmd) rideError(err error) error {
	if c.ctx.Err() == nil && localapi.RefusalOf(err).Code == node.ErrorUnavailable && !errors.As(err, new(*localapi.Error)) {
		return &localapi.Error{Msg: "the daemon could not be reached for the rest of the wait: " + err.Error(), Code: node.ErrorUnavailable, Retryable: true}
	}
	return err
}

func (c *cmd) noMail(o wakeOpts, label string) error {
	if o.watch {
		return errWaitRanOut
	}
	var err error
	if *c.json {
		err = newJSONEncoder(c.stdout()).Encode(waitReport{})
	} else {
		_, err = fmt.Fprintf(c.stdout(), "no new unread messages for %s (waited %d s)\n", display.EscapeDisplay(label), int(o.waitFor.Seconds()))
	}
	if err != nil {
		return outErr(err)
	}
	return errWaitRanOut
}

func (c *cmd) settleBurst(o wakeOpts, g *versionGuard, q localapi.InboxReq, ride waitRide, me string, deadline time.Time, b burst) (burst, error) {
	peek := peekReq(q, me)
	started := time.Now()
	peekBy := deadline.Add(-settleReserve)
	peekCtx, cancel := context.WithDeadline(c.ctx, peekBy)
	defer cancel()
	digest, err := c.unreadDigest(peekCtx, o, g, peek, ride, peekBy)
	if err != nil && !c.peekCutOff(peekCtx, err) {
		return b, err
	}
	changed := time.Now()
	every := min(settlePollMax, o.settle/4)
	for err == nil && time.Since(changed) < o.settle {
		pause := min(every, o.settle-time.Since(changed), time.Until(peekBy))
		if pause <= 0 {
			break
		}
		select {
		case <-c.ctx.Done():
			return b, c.ctx.Err()
		case <-time.After(pause):
		}
		var next string
		if next, err = c.unreadDigest(peekCtx, o, g, peek, ride, peekBy); err != nil {
			if !c.peekCutOff(peekCtx, err) {
				return b, err
			}
			break
		}
		if next != digest {
			digest, changed = next, time.Now()
		}
	}
	by := deadline
	if !deadline.After(started) {
		by = started.Add(waitFinalTry)
	}
	outer := c.ctx
	var stop context.CancelFunc
	c.ctx, stop = context.WithDeadline(outer, by)
	defer func() { c.ctx = outer; stop() }()
	_, fin, err := readInboxRide(c.ctx, g, q, 0, ride)
	if err != nil {
		return b, c.rideError(err)
	}
	if fin.Unread <= 0 || fin.Newest == nil {
		return burst{}, nil
	}
	return burst{unread: fin.Unread, toYou: fin.ToYou, newest: *fin.Newest, oldest: fin.Oldest, mark: fin.Mark}, nil
}

func (c *cmd) peekCutOff(peekCtx context.Context, err error) bool {
	return peekCtx.Err() != nil && c.ctx.Err() == nil && !errors.Is(err, errDaemonUpgraded)
}

func (c *cmd) unreadDigest(ctx context.Context, o wakeOpts, g *versionGuard, peek localapi.InboxReq, ride waitRide, until time.Time) (string, error) {
	return retryLook(ctx, o, c.pace, until, func() (string, error) { return c.peekOnce(ctx, g, peek, ride) })
}

// retryLook repeats a look that failed because the daemon was away, for a
// one-shot wait, up to until.
func retryLook[T any](ctx context.Context, o wakeOpts, pace waitPace, until time.Time, look func() (T, error)) (T, error) {
	for {
		got, err := look()
		if err == nil || o.watch || ctx.Err() != nil || localapi.RefusalOf(err).Code != node.ErrorUnavailable {
			return got, err
		}
		wait := min(pace.filled().retry, time.Until(until))
		if wait <= 0 {
			return got, err
		}
		select {
		case <-ctx.Done():
			return got, err
		case <-time.After(wait):
		}
	}
}

func (c *cmd) peekOnce(ctx context.Context, g *versionGuard, peek localapi.InboxReq, ride waitRide) (string, error) {
	res, err := c.peekPage(ctx, g, peek, ride)
	if err != nil {
		return "", err
	}
	keys := make([]string, 0, len(res.Entries)+1)
	for _, e := range res.Entries {
		keys = append(keys, e.Key+"@"+e.Version)
	}
	slices.Sort(keys)
	return fmt.Sprintf("%d\n%s", res.More, strings.Join(keys, "\n")), nil
}

func (c *cmd) report(o wakeOpts, g *versionGuard, ride waitRide, me, label string, b burst) error {
	now := time.Now()
	age := ""
	if oldest, err := time.Parse(time.RFC3339Nano, b.oldest); err == nil {
		age = display.Age(max(0, now.Sub(oldest)))
	}
	switch {
	case o.print:
		return c.printUnread(o, g, ride, me, label)
	case o.watch && *c.json:
		return outErr(newJSONEncoder(c.stdout()).Encode(b.watchLine(age)))
	case *c.json:
		n := b.newest
		return outErr(newJSONEncoder(c.stdout()).Encode(waitReport{Unread: b.unread, ToYou: b.toYou, Oldest: age, Newest: &waitNewest{
			ID: n.ID, From: display.EscapeDisplay(n.From), FromThisMachine: n.FromThisMachine,
			Edited: n.Edited, ChangedBy: n.ChangedBy, FirstLine: waitLine(n.Text),
		}}))
	}
	_, err := fmt.Fprintln(c.stdout(), wakeLine(label, b, age, now))
	return outErr(err)
}

type outputError struct{ err error }

func (e *outputError) Error() string { return e.err.Error() }

func (e *outputError) Unwrap() error { return e.err }

func outErr(err error) error {
	if err == nil {
		return nil
	}
	return &outputError{err}
}

type watchLine struct {
	ID        string `json:"id"`
	Room      string `json:"room"`
	From      string `json:"from"`
	FirstLine string `json:"first_line"`
	Count     int    `json:"count"`
	ToYou     int    `json:"to_you,omitempty"`
	Oldest    string `json:"oldest,omitempty"`
}

func (b burst) watchLine(age string) watchLine {
	return watchLine{
		ID: entryID(b.newest), Room: roomName(b.newest), From: display.EscapeDisplay(b.newest.From),
		FirstLine: waitLine(b.newest.Text), Count: b.unread, ToYou: b.toYou, Oldest: age,
	}
}

func roomName(e localapi.Entry) string {
	if e.RoomLabel != "" {
		return display.EscapeDisplay(e.RoomLabel)
	}
	return e.Room
}

func wakeLine(label string, b burst, age string, now time.Time) string {
	newest := b.newest
	who := display.EscapeDisplay(newest.From) + authorMark(newest)
	if newest.Edited {
		who += " [edited]"
	}
	if w := node.ChangedWords(newest.ChangedBy, newest.FromThisMachine); w != "" {
		who += " [" + w + "]"
	}
	oldest := ""
	if age != "" {
		oldest = ", oldest " + age
	}
	l := display.EscapeDisplay(label)
	return fmt.Sprintf("%d unread for %s at %s, %s (newest %s from %s: %q%s); read them with your inbox tool or a2p2 inbox --as %s (if your inbox is empty, this notice is stale)",
		b.unread, l, now.UTC().Format("15:04:05Z"), node.ToYouWords(b.unread, b.toYou), shownIDOf(newest, newest.ID), who, waitLine(newest.Text), oldest, l)
}

func (c *cmd) printUnread(o wakeOpts, g *versionGuard, ride waitRide, me, label string) error {
	q := localapi.InboxReq{Agent: me, Room: o.q.Room, Rooms: o.q.Rooms, From: o.q.From, First: o.q.First, NotFrom: o.q.NotFrom, NotFirst: o.q.NotFirst}
	agentPage(&q)
	raw, res, err := readInboxRide(c.ctx, g, q, 0, ride)
	if err != nil {
		return err
	}
	if *c.json {
		_, err = c.stdout().Write(raw)
		return outErr(err)
	}
	as := actingAgent(me)
	buf := new(bytes.Buffer)
	showRoom := o.q.Room == ""
	for _, e := range res.Entries {
		printEntry(buf, e, as, showRoom)
	}
	if len(res.Entries) == 0 {
		buf.WriteString("no matching unread messages\n")
	}
	if res.More > 0 {
		fmt.Fprintf(buf, "(%s: run a2p2 inbox %s to read them)\n", moreUnread(res), actorFlag(me))
	}
	if _, err = c.stdout().Write(buf.Bytes()); err != nil {
		return outErr(err)
	}
	if hint := peekHint(res.Entries, me); hint != "" {
		fmt.Fprintln(c.stderr(), hint)
	}
	return nil
}
