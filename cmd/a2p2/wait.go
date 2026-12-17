package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

const (
	waitDefault = 43200

	waitFirstLine = 60
)

func waitCmd(c *cmd, args []string) error {
	notify := c.fs.Bool("notify", false, "print only a fixed inbox prompt on new mail, silent on timeout")
	watch := c.fs.Bool("watch", false, "keep waiting after delivery or timeout (requires --notify-to)")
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
	roomName := c.scopeFlag("room", "only this room")
	wait := c.fs.Int("wait", waitDefault, "wait up to this many seconds (at most 604800, 7 days)")
	var from, first []string
	c.inboxFilters(&from, &first)
	if err := c.fs.Parse(args); err != nil {
		return errUsage
	}
	if *watch && adapter == "" {
		return flagError("--watch requires --notify-to PATH")
	}
	if adapter != "" && (*notify || *c.json) {
		return flagError("--notify-to cannot be combined with --notify or --json")
	}
	if *notify && *c.json {
		return flagError("--notify and --json cannot be combined")
	}
	if c.fs.NArg() > 0 {
		return usagef("a2p2 wait --as LABEL [--notify | --notify-to PATH [--watch]] [--wait SECONDS] [--room R] [--from LABEL] [--first WORD]: takes no arguments")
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
	q := localapi.InboxReq{Room: *roomName, From: from, First: first, WaitMark: true, SignalOnly: *notify || adapter != ""}
	delivery := wakeDelivery{path: adapter}
	once := func() error { return waitOnce(c, q, waitFor, *notify, &delivery) }
	if *watch {

		ctx, stop := signal.NotifyContext(c.ctx, syscall.SIGHUP)
		defer stop()
		c.ctx = ctx
		return delivery.watchMail(ctx, once)
	}
	return once()
}

func (d *wakeDelivery) watchMail(ctx context.Context, once func() error) error {
	const normal, longest = 2 * time.Second, 8 * time.Second
	var pause time.Duration
	failures := 0
	for ctx.Err() == nil {
		d.overlap = false

		started := d.groupUntil
		if started.IsZero() {
			started = time.Now()
		}
		err := once()
		var delay time.Duration
		switch exitCode(err) {
		case 0:
			failures = 0

			idleLimit := normal
			if d.groupWake {
				idleLimit = longest
			}
			if d.overlap && time.Since(started) < idleLimit {
				pause = min(longest, max(normal, 2*pause))
			} else {
				pause = normal
			}
			if d.groupWake {
				d.groupUntil = time.Now().Add(pause)
				continue
			}
			d.groupUntil = time.Time{}
			delay = pause
		case exitWaitRanOut:

			if !d.groupWake || d.groupUntil.IsZero() || time.Since(d.groupUntil) >= longest {
				d.groupUntil = time.Time{}
				pause = 0
			}
			failures = 0
			continue
		case 1:
			d.groupUntil = time.Time{}
			pause = 0
			if ctx.Err() != nil {
				return nil
			}
			failures++
			if failures == 5 {
				return fmt.Errorf("watch stopped after five consecutive failures: %w", err)
			}
			fmt.Fprintf(os.Stderr, "a2p2: %s. Retrying in five seconds.\n", errorText(err))
			delay = 5 * time.Second
		default:

			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
	}
	return nil
}

type wakeDelivery struct {
	path         string
	agent, batch string
	overlap      bool
	groupWake    bool
	groupUntil   time.Time
}

func (d *wakeDelivery) idleStart() time.Time {
	now := time.Now()
	if d.groupUntil.After(now) {
		return d.groupUntil
	}
	return now
}

func waitOnce(c *cmd, q localapi.InboxReq, waitFor time.Duration, notify bool, delivery *wakeDelivery) error {

	deadline := delivery.idleStart().Add(waitFor)
	asked := waitFor
	var registration localapi.RegisterResp
	var cl *localapi.Client
	outer := c.ctx
	var cancel context.CancelFunc
	c.ctx, cancel = context.WithDeadline(outer, deadline)
	whole := c.ctx
	err := retryUntil(whole, deadline, func() (err error) {

		c.registerFor = registerTry
		if registration, err = c.registerActor("wait", false, true); err == nil {
			cl, err = c.client()
		}
		return err
	})
	cancel()
	c.ctx, c.registerFor = outer, 0
	if err != nil {
		if outer.Err() != nil {
			return outer.Err()
		}
		return startupError(err)
	}
	me := registration.ID
	label := strings.SplitN(me, "@", 2)[0]
	var res localapi.InboxResp
	if waitFor = time.Until(deadline); waitFor > 0 {
		q.Agent = me
		delivery.groupWake = slices.Contains(registration.Features, localapi.FeatureGroupWake)
		ride := waitRide{Any: true, Forever: true, Features: registration.Features, GroupUntil: delivery.groupUntil}
		if _, res, err = readInboxRide(c.ctx, cl, q, waitFor, ride); err != nil {
			if c.ctx.Err() == nil && localapi.RefusalOf(err).Code == node.ErrorUnavailable && !errors.As(err, new(*localapi.Error)) {

				return &localapi.Error{Msg: "the daemon could not be reached for the rest of the wait: " + err.Error(), Code: node.ErrorUnavailable, Retryable: true}
			}
			return err
		}
	}
	if res.Unread <= 0 {
		if notify || delivery.path != "" {
			return errWaitRanOut
		}
		if *c.json {
			err = newJSONEncoder(os.Stdout).Encode(waitReport{})
		} else {
			_, err = fmt.Printf("no new unread messages for %s (waited %d s)\n", display.EscapeDisplay(label), int(asked.Seconds()))
		}
		if err != nil {
			return err
		}
		return errWaitRanOut
	}
	if delivery.path != "" {
		return delivery.accept(c.ctx, cl, me, res)
	}
	if notify {
		if _, err := fmt.Fprintln(os.Stdout, harness.WakePrompt); err != nil {
			return err
		}
		commitMark(cl, me, res.Mark)
		return nil
	}
	newest, n := *res.Newest, res.Unread
	line := waitLine(newest.Text)

	if *c.json {
		report := waitReport{Unread: n, Newest: &waitNewest{
			ID: newest.ID, From: display.EscapeDisplay(newest.From), FromThisMachine: newest.FromThisMachine,
			Edited: newest.Edited, ChangedBy: newest.ChangedBy, FirstLine: line,
		}}
		err := newJSONEncoder(os.Stdout).Encode(report)
		if err == nil {
			commitMark(cl, me, res.Mark)
		}
		return err
	}

	who := display.EscapeDisplay(newest.From) + authorMark(newest)
	if newest.Edited {
		who += " [edited]"
	}
	if w := node.ChangedWords(newest.ChangedBy, newest.FromThisMachine); w != "" {
		who += " [" + w + "]"
	}
	_, err = io.WriteString(os.Stdout, fmt.Sprintf("%d unread for %s (newest %s from %s: %q); read them with your inbox tool or a2p2 inbox --as %s\n",
		n, display.EscapeDisplay(label), shownIDOf(newest, newest.ID), who, line, display.EscapeDisplay(label)))
	if err == nil {
		commitMark(cl, me, res.Mark)
	}
	return err
}

func (d *wakeDelivery) accept(ctx context.Context, cl *localapi.Client, me string, res localapi.InboxResp) error {
	batch := res.Batch
	if !res.SignalOnly {
		batch = ""
	}
	replay := batch != "" && batch == d.batch && me == d.agent
	if !replay {
		if err := deliverWake(ctx, d.path, 30*time.Second); err != nil {
			return err
		}
	}
	if err := commitMark(cl, me, res.Mark); err != nil {

		msg := "wake accepted by adapter but daemon did not confirm the report"
		if replay {
			msg = "duplicate wake skipped but daemon did not confirm the replacement report"
		}
		return &localapi.Error{Code: localapi.RefusalOf(err).Code, Cause: err,
			Msg: msg + ". Check a2p2 status and review the inbox before restarting the watcher"}
	}
	d.overlap = !replay && d.agent == me && res.SignalOnly && res.Overlap
	d.agent, d.batch = me, batch
	return nil
}

func deliverWake(parent context.Context, path string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, harness.WakePrompt)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {

		timedOut := ctx.Err() == context.DeadlineExceeded
		if timedOut {
			err = context.DeadlineExceeded
		}
		state := cmd.ProcessState

		uncertain := cmd.Process != nil && (parent.Err() != nil || state == nil || !state.Exited() || state.ExitCode() == 2)
		if timedOut || uncertain {
			return &localapi.Error{Code: node.ErrorUnavailable, Cause: err,
				Msg: "wake adapter stopped (" + err.Error() + "). The prompt may already be queued. Check the session and inbox before restarting"}
		}
		return fmt.Errorf("wake adapter failed: %w", err)
	}
	return nil
}

type waitReport struct {
	Unread int         `json:"unread"`
	Newest *waitNewest `json:"newest"`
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
