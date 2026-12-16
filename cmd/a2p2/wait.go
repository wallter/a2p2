package main

// a2p2 wait: wait for unread mail without reading or confirming it (D118).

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

	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

const (
	// waitDefault is the default --wait of a2p2 wait: 12 hours.
	waitDefault = 43200
	// waitFirstLine is how many characters of the newest message's first line the report shows.
	waitFirstLine = 60
)

// waitCmd is `a2p2 wait`: it ends with exit 0 when the label has unread
// messages passing the filters whose versions it has not reported,
// with exit 3 when the time runs out. It reconnects to a
// daemon that stops meanwhile and marks nothing seen.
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
		// Keep the wrapper's clean terminal hangup in addition to
		// the interrupt and termination signals handled by main.
		ctx, stop := signal.NotifyContext(c.ctx, syscall.SIGHUP)
		defer stop()
		c.ctx = ctx
		return delivery.watchMail(ctx, once)
	}
	return once()
}

// watchMail repeats the same filtered wait. Retry a failed handoff with
// a fresh look so that mail read in the meantime drops out of the batch.
func (d *wakeDelivery) watchMail(ctx context.Context, once func() error) error {
	const normal, longest = 2 * time.Second, 8 * time.Second
	var pause time.Duration
	failures := 0
	for ctx.Err() == nil {
		d.overlap = false
		// Measure idle time from the last window's end, even when
		// several short waits expired before the next delivery.
		started := d.groupUntil
		if started.IsZero() {
			started = time.Now()
		}
		err := once()
		var delay time.Duration
		switch exitCode(err) {
		case 0:
			failures = 0
			// A grouping daemon can release a reader that catches up
			// early. Count paced arrivals as a burst there, but keep
			// the shorter cutoff for unconditional CLI sleeps (D137).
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
			// An expired window adds no delay to the next wait. Keep
			// its timestamp only while this could still be a burst.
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
			// A refused request or an accepted but unconfirmed wake
			// needs attention before another delivery is safe.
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

// wakeDelivery belongs to one invocation with fixed room and filters.
// The daemon may forget its mark while this watcher is still running.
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
	// One absolute deadline bounds connecting, registering and the wait: a
	// registration that stalls ends at it, and a daemon that restarts just
	// now is waited for.
	// Start the idle budget where the old CLI pause would end. Otherwise
	// --wait 1 can reset the burst schedule before the next delivery.
	deadline := delivery.idleStart().Add(waitFor)
	asked := waitFor
	var registration localapi.RegisterResp
	var cl *localapi.Client
	outer := c.ctx
	var cancel context.CancelFunc
	c.ctx, cancel = context.WithDeadline(outer, deadline)
	whole := c.ctx
	err := retryUntil(whole, deadline, func() (err error) {
		// Each attempt is short: a request accepted and never answered must
		// not use the whole wait.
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
				// Reconnecting failed for the whole remaining time: exit 2.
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
			_, err = fmt.Printf("no new unread messages for %s (waited %d s)\n", node.EscapeDisplay(label), int(asked.Seconds()))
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
	// Reported only once completely written: the daemon moves its reported
	// set on this commit, so a failed write, an answer that never arrived, or
	// a command that died first leaves the mail to be reported again, never
	// swallowed (D118).
	if *c.json {
		report := waitReport{Unread: n, Newest: &waitNewest{
			ID: newest.ID, From: node.EscapeDisplay(newest.From), FromThisMachine: newest.FromThisMachine,
			Edited: newest.Edited, ChangedBy: newest.ChangedBy, FirstLine: line,
		}}
		err := newJSONEncoder(os.Stdout).Encode(report)
		if err == nil {
			commitMark(cl, me, res.Mark)
		}
		return err
	}
	// The author and editor are written as inbox writes them: where the
	// author is, and whether the text is a replacement and by whom.
	who := node.EscapeDisplay(newest.From) + authorMark(newest)
	if newest.Edited {
		who += " [edited]"
	}
	if w := node.ChangedWords(newest.ChangedBy, newest.FromThisMachine); w != "" {
		who += " [" + w + "]"
	}
	_, err = io.WriteString(os.Stdout, fmt.Sprintf("%d unread for %s (newest %s from %s: %q); read them with your inbox tool or a2p2 inbox --as %s\n",
		n, node.EscapeDisplay(label), shownIDOf(newest, newest.ID), who, line, node.EscapeDisplay(label)))
	if err == nil {
		commitMark(cl, me, res.Mark)
	}
	return err
}

// accept restores a lost daemon mark silently only for the exact batch
// already accepted. Older daemons supply no batch, so always hand off.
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
		// Exit 2 stops the watcher before another delivery can be queued.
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

// deliverWake runs only the local adapter selected by the caller. No
// message data or mark token goes to it. A failed handoff must leave
// the report uncommitted so a restarted watcher can try again.
func deliverWake(parent context.Context, path string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, harness.WakePrompt)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		// The adapter can lose its own acknowledgement before our
		// deadline. Exit 2 reports the same uncertainty as a timeout
		// or signal. Leave the mark uncommitted and stop (D144).
		timedOut := ctx.Err() == context.DeadlineExceeded
		if timedOut {
			err = context.DeadlineExceeded
		}
		state := cmd.ProcessState
		// A stop before launch is clean. Once started, the adapter may
		// already have queued a prompt when the watcher interrupts it.
		uncertain := cmd.Process != nil && (parent.Err() != nil || state == nil || !state.Exited() || state.ExitCode() == 2)
		if timedOut || uncertain {
			return &localapi.Error{Code: node.ErrorUnavailable, Cause: err,
				Msg: "wake adapter stopped (" + err.Error() + "). The prompt may already be queued. Check the session and inbox before restarting"}
		}
		return fmt.Errorf("wake adapter failed: %w", err)
	}
	return nil
}

// Unread counts newly reported versions only. On timeout Newest is null.
type waitReport struct {
	Unread int         `json:"unread"`
	Newest *waitNewest `json:"newest"`
}

// waitNewest is the newest message of a wait's --json: the full id, and the
// author and editor fields inbox --json carries.
type waitNewest struct {
	ID              string `json:"id"`
	From            string `json:"from"`
	FromThisMachine bool   `json:"from_this_machine,omitempty"`
	Edited          bool   `json:"edited,omitempty"`
	ChangedBy       string `json:"changed_by,omitempty"`
	FirstLine       string `json:"first_line"`
}

// startupError is err of finding or starting the daemon as the exit 2 of a
// daemon that cannot be reached, unless it is already an answer or a usage error.
func startupError(err error) error {
	var le *localapi.Error
	if errors.As(err, &le) || errors.Is(err, errUsage) || errors.Is(err, errNoTerminal) {
		return err
	}
	return &localapi.Error{Msg: err.Error(), Code: node.ErrorUnavailable, Retryable: true}
}

// waitLine is the first line of text, at most waitFirstLine characters, escaped for display.
func waitLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	if r := []rune(line); len(r) > waitFirstLine {
		line = string(r[:waitFirstLine]) + "…"
	}
	return node.EscapeDisplay(line)
}

// commitMark retries the same token once on an outage. Only adapter
// delivery needs the result. Printed reports retain D118's best effort.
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
	// A daemon may read the request and never reply. Reserve time for
	// a second attempt without extending the overall handoff deadline.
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

// markCommitFor is how long a commit may take after the report is printed.
const markCommitFor = 2 * time.Second
