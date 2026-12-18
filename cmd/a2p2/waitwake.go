package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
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
	newest localapi.Entry
	oldest string
	mark   string
}

func (c *cmd) wakeLoop(o wakeOpts) error {
	guard := &versionGuard{}
	if o.watch {
		ctx, stop := signal.NotifyContext(c.ctx, syscall.SIGHUP)
		defer stop()
		c.ctx = ctx
	}
	var downSince time.Time
	for {
		err := c.wakeRound(o, guard)
		var out *outputError
		switch {
		case !o.watch, errors.As(err, &out), errors.Is(err, errDaemonUpgraded):
			return err
		case err == nil, errors.Is(err, errWaitRanOut):
			downSince = time.Time{}
		case c.ctx.Err() != nil:
			return nil
		case localapi.RefusalOf(err).Code == node.ErrorUnavailable:
			if downSince.IsZero() {
				downSince = time.Now()
			}
			if time.Since(downSince) >= waitRetryFor {
				return err
			}
			select {
			case <-c.ctx.Done():
				return nil
			case <-time.After(waitRetry):
			}
		default:
			return err
		}
	}
}

func (c *cmd) wakeRound(o wakeOpts, guard *versionGuard) error {
	deadline := time.Now().Add(o.waitFor)
	var giveUp time.Duration
	if o.watch {
		giveUp = waitRetry
	}
	registration, cl, err := c.connectWait(deadline, giveUp)
	if err != nil {
		return err
	}
	guard.cl = cl
	if err := guard.check(c.ctx); err != nil {
		return err
	}
	me := registration.ID
	label := strings.SplitN(me, "@", 2)[0]
	q := o.q
	q.Agent = me
	ride := waitRide{Any: true, Forever: !o.watch, NoRetry: o.watch, Features: registration.Features}
	var res localapi.InboxResp
	if left := time.Until(deadline); left > 0 {
		if _, res, err = readInboxRide(c.ctx, guard, q, left, ride); err != nil {
			return c.rideError(err)
		}
	}
	if res.Unread <= 0 || res.Newest == nil {
		return c.noMail(o, label)
	}
	b := burst{unread: res.Unread, newest: *res.Newest, oldest: res.Oldest, mark: res.Mark}
	if o.settle > 0 {
		if b, err = c.settleBurst(o, guard, cl, q, ride, me, deadline, b); err != nil {
			return err
		}
		if b.unread == 0 {
			return c.noMail(o, label)
		}
	}
	err = c.report(o, guard, ride, me, label, b)
	if err == nil {
		commitMark(cl, me, b.mark)
	}
	return err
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
		err = newJSONEncoder(os.Stdout).Encode(waitReport{})
	} else {
		_, err = fmt.Printf("no new unread messages for %s (waited %d s)\n", display.EscapeDisplay(label), int(o.waitFor.Seconds()))
	}
	if err != nil {
		return outErr(err)
	}
	return errWaitRanOut
}

func (c *cmd) settleBurst(o wakeOpts, g *versionGuard, cl *localapi.Client, q localapi.InboxReq, ride waitRide, me string, deadline time.Time, b burst) (burst, error) {
	if !slices.Contains(ride.Features, localapi.FeatureMarkSalt) {
		return b, errDaemonOlder
	}
	by := deadline
	if floor := time.Now().Add(waitFinalTry); by.Before(floor) {
		by = floor
	}
	outer := c.ctx
	var cancel context.CancelFunc
	c.ctx, cancel = context.WithDeadline(outer, by)
	defer func() { c.ctx = outer; cancel() }()
	quietQ := q
	quietQ.MarkSalt = newSalt()
	defer c.retireSalt(cl, me, quietQ.MarkSalt)
	var commitErr error
	for {
		quiet := min(o.settle, time.Until(deadline)-waitFinalTry)
		if quiet <= 0 {
			break
		}
		_, res, err := readInboxRide(c.ctx, g, quietQ, quiet, ride)
		if err != nil {
			return b, c.rideError(err)
		}
		if res.Unread <= 0 {
			commitErr = nil
			break
		}
		if commitErr = commitMarkWithin(c.ctx, cl, me, res.Mark); commitErr != nil {
			select {
			case <-c.ctx.Done():
				return b, c.ctx.Err()
			case <-time.After(min(waitRetry, max(0, time.Until(deadline)))):
			}
		}
	}
	if commitErr != nil {
		return b, c.rideError(commitErr)
	}
	_, fin, err := readInboxRide(c.ctx, g, q, 0, ride)
	if err != nil {
		return b, c.rideError(err)
	}
	if fin.Unread <= 0 || fin.Newest == nil {
		return burst{}, nil
	}
	return burst{unread: fin.Unread, newest: *fin.Newest, oldest: fin.Oldest, mark: fin.Mark}, nil
}

func (c *cmd) retireSalt(cl rawClient, me, salt string) {
	ctx, cancel := context.WithTimeout(context.Background(), markCommitFor)
	defer cancel()
	cl.CallRaw(ctx, "inbox_mark_commit", localapi.MarkCommitReq{Agent: me, RetireSalt: salt}, nil)
}

func newSalt() string {
	var raw [8]byte
	rand.Read(raw[:])
	return hex.EncodeToString(raw[:])
}

func (c *cmd) report(o wakeOpts, g *versionGuard, ride waitRide, me, label string, b burst) error {
	age, _ := oldestAge(b.oldest, time.Now())
	switch {
	case o.print:
		return c.printUnread(o, g, ride, me, label)
	case o.watch && *c.json:
		return outErr(newJSONEncoder(os.Stdout).Encode(watchLine{
			ID: b.newest.ID, Room: roomName(b.newest), From: display.EscapeDisplay(b.newest.From),
			FirstLine: waitLine(b.newest.Text), Count: b.unread, Oldest: age,
		}))
	case *c.json:
		n := b.newest
		return outErr(newJSONEncoder(os.Stdout).Encode(waitReport{Unread: b.unread, Oldest: age, Newest: &waitNewest{
			ID: n.ID, From: display.EscapeDisplay(n.From), FromThisMachine: n.FromThisMachine,
			Edited: n.Edited, ChangedBy: n.ChangedBy, FirstLine: waitLine(n.Text),
		}}))
	}
	_, err := fmt.Fprintln(os.Stdout, wakeLine(label, b, age))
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
	Oldest    string `json:"oldest,omitempty"`
}

func roomName(e localapi.Entry) string {
	if e.RoomLabel != "" {
		return display.EscapeDisplay(e.RoomLabel)
	}
	return e.Room
}

func wakeLine(label string, b burst, age string) string {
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
	return fmt.Sprintf("%d unread for %s (newest %s from %s: %q%s); read them with your inbox tool or a2p2 inbox --as %s",
		b.unread, l, shownIDOf(newest, newest.ID), who, waitLine(newest.Text), oldest, l)
}

func (c *cmd) printUnread(o wakeOpts, g *versionGuard, ride waitRide, me, label string) error {
	q := localapi.InboxReq{Agent: me, Room: o.q.Room, From: o.q.From, First: o.q.First, NotFirst: o.q.NotFirst}
	raw, res, err := readInboxRide(c.ctx, g, q, 0, ride)
	if err != nil {
		return err
	}
	if *c.json {
		_, err = os.Stdout.Write(raw)
		return outErr(err)
	}
	as := actingAgent(me)
	buf := new(bytes.Buffer)
	for _, e := range res.Entries {
		printEntry(buf, e, as)
	}
	if len(res.Entries) == 0 {
		buf.WriteString("no matching unread messages\n")
	}
	if res.More > 0 {
		fmt.Fprintf(buf, "(%d more unread: run a2p2 inbox again)\n", res.More)
	}
	if _, err = os.Stdout.Write(buf.Bytes()); err != nil {
		return outErr(err)
	}
	if hint := peekHint(res.Entries, me); hint != "" {
		fmt.Fprintln(os.Stderr, hint)
	}
	return nil
}
