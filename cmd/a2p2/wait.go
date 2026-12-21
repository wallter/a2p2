package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

const (
	waitDefault = int(inboxWaitMax / time.Second)

	waitFirstLine = 60

	waitSettleMax = 300
)

func waitCmd(c *cmd, args []string) error {
	notify := c.fs.Bool("notify", false, "print only a fixed inbox prompt on new mail, silent on timeout")
	watch := c.fs.Bool("watch", false, "keep waiting: with --notify-to repeat the adapter, else print one line per new mail (or settled burst) and never exit on mail")
	printMail := c.fs.Bool("print", false, "on mail, print the unread messages as inbox --peek does and exit 0, marking nothing seen")
	settle := c.fs.Int("settle", 0, "after the first mail keep waiting until this many seconds pass with no more mail, so a burst is one wake (0 to 300)")
	var adapter string
	c.fs.Func("notify-to", "run the adapter at `PATH` with the fixed prompt (0 accepted, 1 retryable, 2 uncertain)", func(path string) error {
		if dir, _ := filepath.Split(path); dir == "" || adapter != "" {
			return errors.New("give one explicit executable path, such as ./notify")
		}
		if _, err := exec.LookPath(path); err != nil {
			return err
		}
		adapter = path
		return nil
	})
	rooms := c.inboxRooms()
	allRooms := c.fs.Bool("all-rooms", false, "wait across every room (same as omitting --room)")
	wait := c.fs.Int("wait", waitDefault, "wait up to this many seconds (default and at most 604800, 7 days); with --watch, per round")
	var from, first, notFirst []string
	c.inboxFilters(&from, &first)
	c.notFirstFilter(&notFirst)
	if err := c.fs.Parse(args); err != nil {
		return errUsage
	}
	if err := checkWaitFlags(c, *watch, *notify, *printMail, adapter != "", *settle); err != nil {
		return err
	}
	if *allRooms && len(*rooms) > 0 {
		return flagError("use --room or --all-rooms, not both")
	}
	if c.fs.NArg() > 0 {
		return usagef("a2p2 wait --as LABEL [--print] [--settle SECONDS] [--notify | --notify-to PATH] [--watch] [--wait SECONDS] [--room R | --all-rooms]... [--from LABEL] [--first WORD] [--not-first WORD]: takes no arguments")
	}
	waitFor, err := inboxWait(*wait)
	if err != nil {
		return err
	}
	if waitFor == 0 {
		return flagError("--wait takes 1 to 604800 seconds")
	}
	if *c.as == "" {
		return usagef("a2p2 wait needs --as LABEL: the mailbox it waits for")
	}
	room, names := rooms.scope()
	q := localapi.InboxReq{Room: room, Rooms: names, From: from, First: first, NotFirst: notFirst, WaitMark: true, SignalOnly: *notify || adapter != ""}
	if !*notify && adapter == "" {
		return c.wakeLoop(wakeOpts{q: q, waitFor: waitFor, print: *printMail, watch: *watch, settle: time.Duration(*settle) * time.Second})
	}
	delivery := wakeDelivery{path: adapter}
	once := func() error { return waitOnce(c, q, waitFor, &delivery) }
	if *watch {
		delivery.watching = true
		ctx, stop := signal.NotifyContext(c.ctx, syscall.SIGHUP)
		defer stop()
		c.ctx = ctx
		return delivery.watchMail(ctx, once)
	}
	return once()
}

func checkWaitFlags(c *cmd, watch, notify, printMail, adapter bool, settle int) error {
	switch {
	case adapter && (notify || *c.json):
		return flagError("--notify-to cannot be combined with --notify or --json")
	case notify && *c.json:
		return flagError("--notify and --json cannot be combined")
	case watch && notify:
		return flagError("--watch takes --notify-to PATH or prints lines; --notify is for one wait")
	case printMail && (watch || notify || adapter):
		return flagError("--print cannot be combined with --watch, --notify or --notify-to")
	case settle < 0 || settle > waitSettleMax:
		return flagError(fmt.Sprintf("--settle takes 0 to %d seconds", waitSettleMax))
	case settle > 0 && (notify || adapter):
		return flagError("--settle cannot be combined with --notify or --notify-to")
	}
	return nil
}

func (c *cmd) connectWait(deadline time.Time, giveUp time.Duration) (localapi.RegisterResp, *localapi.Client, error) {
	var registration localapi.RegisterResp
	var cl *localapi.Client
	retryEnd := deadline
	if giveUp > 0 {
		retryEnd = minTime(deadline, time.Now().Add(giveUp))
	}
	outer := c.ctx
	var cancel context.CancelFunc
	c.ctx, cancel = context.WithDeadline(outer, retryEnd)
	err := retryUntil(c.ctx, retryEnd, func() (err error) {
		c.registerFor = registerTry
		if registration, err = c.registerActor("wait", false); err == nil {
			cl, err = c.client()
		}
		return err
	})
	cancel()
	c.ctx, c.registerFor = outer, 0
	if err != nil {
		if outer.Err() != nil {
			return registration, nil, outer.Err()
		}
		return registration, nil, startupError(err)
	}
	return registration, cl, nil
}

func waitOnce(c *cmd, q localapi.InboxReq, waitFor time.Duration, delivery *wakeDelivery) error {
	deadline := delivery.idleStart().Add(waitFor)
	registration, cl, err := c.connectWait(deadline, 0)
	if err != nil {
		return delivery.transient(c, err)
	}
	delivery.guard.cl = cl
	if err := delivery.verified(c.ctx); err != nil {
		if delivery.watching && c.ctx.Err() != nil {
			return nil
		}
		return err
	}
	me := registration.ID
	var res localapi.InboxResp
	if waitFor = time.Until(deadline); waitFor > 0 {
		q.Agent = me
		ride := waitRide{Any: true, Forever: true, Features: registration.Features, GroupUntil: delivery.groupUntil}
		if _, res, err = readInboxRide(c.ctx, &delivery.guard, q, waitFor, ride); err != nil {
			if c.ctx.Err() == nil && localapi.RefusalOf(err).Code == node.ErrorUnavailable && !errors.As(err, new(*localapi.Error)) {

				err = &localapi.Error{Msg: "the daemon could not be reached for the rest of the wait: " + err.Error(), Code: node.ErrorUnavailable, Retryable: true}
			}
			return delivery.transient(c, err)
		}
	}
	if res.Unread <= 0 {
		return errWaitRanOut
	}
	if delivery.path != "" {
		return delivery.accept(c.ctx, cl, me, res)
	}
	if _, err := fmt.Fprintln(os.Stdout, harness.WakePrompt); err != nil {
		return err
	}
	commitMark(cl, me, res.Mark)
	return nil
}

type waitReport struct {
	Unread int         `json:"unread"`
	Oldest string      `json:"oldest,omitempty"`
	Newest *waitNewest `json:"newest"`

	AlreadyRead bool `json:"already_read,omitempty"`
}

type waitNewest struct {
	ID              string `json:"id"`
	From            string `json:"from"`
	FromThisMachine bool   `json:"from_this_machine,omitempty"`
	Edited          bool   `json:"edited,omitempty"`
	ChangedBy       string `json:"changed_by,omitempty"`
	FirstLine       string `json:"first_line"`
}

func startupError(err error) error {
	var le *localapi.Error
	if errors.As(err, &le) || errors.Is(err, errUsage) || errors.Is(err, errNoTerminal) {
		return err
	}
	if !unreachable(err) {
		return &localapi.Error{Msg: err.Error(), User: true}
	}
	return &localapi.Error{Msg: err.Error(), Code: node.ErrorUnavailable, Retryable: true}
}

func waitLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	if r := []rune(line); len(r) > waitFirstLine {
		line = string(r[:waitFirstLine]) + "…"
	}
	return display.EscapeDisplay(line)
}

func commitMark(cl rawClient, me, mark string) error {
	ctx, cancel := context.WithTimeout(context.Background(), markCommitFor)
	defer cancel()
	req := localapi.MarkCommitReq{Agent: me, Mark: mark}
	commit := func(ctx context.Context) error {
		var resp localapi.MarkCommitResp
		if _, err := cl.CallRaw(ctx, "inbox_mark_commit", req, &resp); err != nil {
			return err
		}
		if resp.Unconfirmed {
			return &localapi.Error{Code: node.ErrorNotFound, Msg: "wait report is no longer current"}
		}
		return nil
	}

	first, stop := context.WithTimeout(ctx, markCommitFor/2)
	err := commit(first)
	stop()
	if err == nil || localapi.RefusalOf(err).Code != node.ErrorUnavailable {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(100 * time.Millisecond):
		return commit(ctx)
	}
}

const markCommitFor = 2 * time.Second
