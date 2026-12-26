package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func historyCommand(room string) string {
	if room == "" {
		return "a2p2 history --room ROOM"
	}
	return "a2p2 history --room " + display.EscapeDisplay(room)
}

func (c *cmd) inboxFilters(from, first *[]string) {
	c.selector("from", "only messages from this author, LABEL or LABEL@MACHINE (repeatable: any of them)", func(s string) {
		*from = append(*from, s)
	})
	c.selector("first", "only messages whose first word is WORD, a trailing colon optional, case-sensitive: DONE (repeatable: any of them)", func(s string) {
		*first = append(*first, s)
	})
}

func (c *cmd) inboxRooms() *multi {
	var rooms multi
	c.selector("room", "check this room (repeatable, default every room)", func(name string) {
		if !slices.Contains(rooms, name) {
			rooms.Set(name)
		}
	})
	return &rooms
}

func (rooms multi) scope() (string, []string) {
	if len(rooms) == 1 {
		return rooms[0], nil
	}
	return "", rooms
}

func inbox(c *cmd, args []string) error {
	rooms := c.inboxRooms()
	maxBytes := c.fs.Int("max-bytes", 0, "page budget in bytes (default: 18000 for an agent, 9500 under Antigravity, no limit for the person)")
	limit := c.fs.Int("limit", 0, "at most this many entries")
	peek := c.fs.Bool("peek", false, "do not mark the entries as seen")
	thread := c.scopeFlag("thread", "show this message's thread (or the replies under it)")
	after := c.scopeFlag("after", "with --thread: only messages after ID")
	before := c.scopeFlag("before", "with --thread and --after: stop before ID, as a thread view's hint says")
	var from, first []string
	c.inboxFilters(&from, &first)
	if err := c.fs.Parse(args); err != nil {
		return errUsage
	}
	if c.fs.NArg() > 0 {
		return usagef("a2p2 inbox takes no arguments; one thread is --thread ID, and a2p2 inbox -h lists the flags")
	}
	if err := notNegative("--limit", *limit); err != nil {
		return err
	}
	roomName, names := rooms.scope()
	if n := *maxBytes; n != 0 && (n < node.MinInboxBytes || n > node.MaxInboxBytes) {
		return flagError(fmt.Sprintf("--max-bytes takes 0 or %d to %d", node.MinInboxBytes, node.MaxInboxBytes))
	}
	switch {
	case *before != "" && (*thread == "" || *after == ""):
		return flagError("--before goes with --thread ID --after ID, as a thread view's hint gives them")
	case *after != "" && *thread == "":
		return flagError("--after goes with --thread ID")
	case *thread != "" && (len(*rooms) > 0 || *limit > 0 || len(from) > 0 || len(first) > 0):
		return flagError("for a thread view use --thread ID [--after ID] [--max-bytes N]. Leave out --room, --limit, --from and --first")
	}

	registration, err := c.registerActor("inbox", !*peek && *thread == "")
	if err != nil {
		return err
	}
	me := registration.ID
	as := actingAgent(me)
	cl, err := c.client()
	if err != nil {
		return err
	}
	if *thread != "" {
		budget := threadBudget{bytes: *maxBytes, given: c.flagSet("max-bytes")}
		req := localapi.ThreadReq{Agent: me, ID: *thread, After: *after, Before: *before}
		if err := budget.apply(&req); err != nil {
			return err
		}
		var th localapi.Entries
		if err := c.call("thread", req, &th, func(out io.Writer) {
			printThread(out, th, req, budget, as)
		}); err != nil {
			return err
		}
		return c.delivered(me, th.Completed())
	}
	q := localapi.InboxReq{Agent: me, Room: roomName, Rooms: names, Older: !*peek, MaxBytes: *maxBytes, Limit: *limit, From: from, First: first}
	if *maxBytes == 0 {
		agentPage(&q)
	}
	var res localapi.InboxResp
	raw, err := cl.CallRaw(c.ctx, "inbox", q, &res)
	if err != nil {
		return err
	}

	if !*c.json {
		buf := bytes.NewBuffer(raw[:0])
		if len(res.Entries) == 0 {
			buf.WriteString(emptyInbox(res, len(from)+len(first) > 0, me, roomName) + "\n")
		}
		printUnread(buf, res, as, roomName)
		if res.More > 0 {
			next := "run a2p2 inbox again to read on"
			if *peek {
				next = "--peek marks nothing, so run it without --peek to read on"
			}
			fmt.Fprintf(buf, "(%s: %s)\n", moreUnread(res), next)
		}
		if res.Questions > 0 {
			fmt.Fprintf(buf, "%s: a2p2 doctor --wait 0 lists all, a2p2 reply ID TEXT answers one\n", openQuestions(res.Questions))
		}
		raw = buf.Bytes()
	}

	if err := writeRaw(c.stdout(), raw); err != nil {
		return err
	}
	if len(res.Entries) == 0 {
		return nil
	}
	if *peek {
		if hint := peekHint(res.Entries, me); hint != "" && !*c.json {
			fmt.Fprintln(c.stderr(), hint)
		}
		return nil
	}
	return c.delivered(me, res.SeenEntries())
}

// delivered marks seen what the command has printed whole.
func (c *cmd) delivered(me string, entries []localapi.SeenEntry) error {
	if len(entries) == 0 {
		return nil
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	return cl.Call(c.ctx, "seen", localapi.SeenReq{Agent: me, Entries: entries}, nil)
}

// emptyInbox is the one line of a read that found nothing.
func emptyInbox(res localapi.InboxResp, filtered bool, me, room string) string {
	line := "no unread messages"
	if filtered {
		line = "no matching unread messages"
	}
	if res.Earlier > 0 {
		n, cmd := res.Earlier, historyCommand(room)
		if len(res.EarlierRooms) > 0 {
			n, cmd = res.EarlierRooms[0].Count, historyCommand(res.EarlierRooms[0].Select)
		}
		return line + "; " + node.NewHereNote(strings.SplitN(me, "@", 2)[0], n, cmd)
	}
	if left := node.LeftOutText(res.LeftOut); left != "" {
		line += "; " + left + ": a2p2 history --skipped " + actorFlag(me)
	}
	return line
}

// printUnread prints a page of unread mail, for inbox and wait alike.
func printUnread(w io.Writer, res localapi.InboxResp, as, room string) {
	for _, e := range res.Entries {
		printEntry(w, e, as, room == "")
	}
	if res.Older > 0 {
		fmt.Fprintf(w, "(%s: see %s)\n", node.OlderPosts(res.Older), historyCommand(room))
	}
	if len(res.Waiting) > 0 {
		fmt.Fprintf(w, "(%d stream(s) still being fetched from other machines)\n", len(res.Waiting))
	}
	for _, l := range res.Clock {
		fmt.Fprintln(w, "("+l+")")
	}
}

func openQuestions(n int) string {
	if n == 1 {
		return "1 question still waits for your answer"
	}
	return fmt.Sprintf("%d questions still wait for your answer", n)
}

// moreUnread counts what a page left out.
func moreUnread(res localapi.InboxResp) string {
	return fmt.Sprintf("%d more unread, %s", res.More, node.ToYouWords(res.More, res.MoreToYou))
}

func (c *cmd) flagSet(name string) bool {
	set := false
	c.fs.Visit(func(f *flag.Flag) { set = set || f.Name == name })
	return set
}

// agentPage bounds a read by an agent to what its harness shows of a command's
// output, measured as printed, because what a read lists is marked seen.
func agentPage(q *localapi.InboxReq) {
	if actingAgent(q.Agent) == "" {
		return
	}
	n := pageBytes()
	q.MaxBytes, q.Ceiling, q.AsSent = n, n, true
}

func actorFlag(me string) string {
	if l := actingAgent(me); l != "" {
		return "--as " + display.EscapeDisplay(l)
	}
	return "--person"
}

var errWaitRanOut = errors.New("the wait ran out")

func exitCode(err error) int {
	var le *localapi.Error
	var tl *tooLongError
	var ce childExit
	switch {
	case err == nil:
		return 0
	case errors.As(err, &ce):
		return int(ce)
	case errors.Is(err, errWaitRanOut):
		return exitWaitRanOut
	case errors.As(err, &tl):
		return exitTooLong
	case errors.As(err, &le) && (le.Code == node.ErrorInternal || le.Code == node.ErrorStorage):
		return 1
	case errors.As(err, &le):
		return 2
	case errors.Is(err, errUsage):
		return 2
	}
	return 1
}

const (
	exitWaitRanOut = 3
	exitTooLong    = 6
)
