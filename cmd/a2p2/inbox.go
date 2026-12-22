package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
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

func (c *cmd) excludeFilters(notFrom, notFirst *[]string) {
	c.selector("not-from", "leave out messages from this author, LABEL or LABEL@MACHINE (repeatable): they stay unread", func(s string) {
		*notFrom = append(*notFrom, s)
	})
	c.selector("not-first", "leave out messages whose first word is WORD, a trailing colon optional, case-sensitive (repeatable): they stay unread", func(s string) {
		*notFirst = append(*notFirst, s)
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
	wait := c.fs.Int("wait", 0, "wait up to this many seconds (at most 604800, 7 days) for a message")
	maxBytes := c.fs.Int("max-bytes", 0, "inbox page budget in bytes (without the flag: 18000 for an agent, 9500 under Antigravity, no limit for the person; 0 means no limit)")
	limit := c.fs.Int("limit", 0, "at most this many entries")
	peek := c.fs.Bool("peek", false, "do not mark the entries as seen")
	thread := c.scopeFlag("thread", "show this message's thread (or the replies under it); marks nothing")
	after := c.scopeFlag("after", "only messages after ID (with --thread --wait, sets the wait baseline and prints the full thread)")
	before := c.scopeFlag("before", "with --thread and --after: stop before ID, as a thread view's hint says")
	var from, first, notFrom, notFirst []string
	c.inboxFilters(&from, &first)
	c.excludeFilters(&notFrom, &notFirst)
	if err := c.fs.Parse(args); err != nil {
		return errUsage
	}
	if c.fs.NArg() > 0 {
		return usagef("a2p2 inbox [--room R]... [--wait SECONDS] [--limit N] [--max-bytes N] [--peek] [--thread ID] [--after ID] [--from LABEL] [--first WORD] [--not-first WORD]: takes no arguments")
	}
	waitFor, err := inboxWait(*wait)
	if err != nil {
		return err
	}
	if err := notNegative("--limit", *limit); err != nil {
		return err
	}
	roomName, names := rooms.scope()
	if len(names) > 0 && *thread != "" {
		return flagError("use at most one --room with --thread")
	}
	if *maxBytes != 0 {
		if *maxBytes < node.MinInboxBytes || *maxBytes > node.MaxInboxBytes {
			return flagError(fmt.Sprintf("--max-bytes takes 0 or %d to %d", node.MinInboxBytes, node.MaxInboxBytes))
		}
		if *thread != "" && waitFor > 0 {
			return flagError("--max-bytes cannot be combined with --thread --wait")
		}
	}
	filtered := *after != "" || len(from) > 0 || len(first) > 0 || len(notFrom) > 0 || len(notFirst) > 0
	threadView := *thread != "" && waitFor == 0
	if *before != "" && (!threadView || *after == "") {
		return flagError("--before goes with --thread ID --after ID, as a thread view's hint gives them")
	}
	if threadView && (len(*rooms) > 0 || *limit > 0 || len(from) > 0 || len(first) > 0 || len(notFrom) > 0 || len(notFirst) > 0) {
		return flagError("for a thread view use --thread ID [--after ID] [--max-bytes N]. Leave out --room, --limit, --from, --first, --not-from and --not-first")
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
	if threadView {
		budget := threadBudget{bytes: *maxBytes, given: c.flagSet("max-bytes")}
		req := localapi.ThreadReq{Agent: me, ID: *thread, After: *after, Before: *before}
		if err := budget.apply(&req, registration.Features); err != nil {
			return err
		}
		var th localapi.Entries
		return c.call("thread", req, &th, func(out io.Writer) {
			printThread(out, th, req, budget, as)
		})
	}
	if *thread != "" {
		q := localapi.InboxReq{Agent: me, Room: roomName, Limit: *limit, After: *after, From: from, First: first, NotFrom: notFrom, NotFirst: notFirst, Thread: *thread}
		return c.threadWait(cl, q, waitFor, as, registration.Features)
	}

	q := localapi.InboxReq{Agent: me, Room: roomName, Rooms: names, MaxBytes: *maxBytes, Limit: *limit, After: *after, From: from, First: first, NotFrom: notFrom, NotFirst: notFirst}
	if !c.flagSet("max-bytes") {
		agentPage(&q)
	}
	raw, res, err := c.guardedRead(cl, q, waitFor, registration.Features)
	if err != nil {
		return err
	}

	if !*c.json {
		buf := bytes.NewBuffer(raw[:0])
		if len(res.Entries) == 0 {
			none := "no unread messages"
			if filtered {
				none = "no matching unread messages"
			}
			if waitFor > 0 {

				fmt.Fprintf(buf, "%s (waited %d s)\n", none, int(waitFor.Seconds()))
			} else {
				buf.WriteString(none + "\n")
			}
			if len(res.Filtered) > 0 {
				buf.WriteString(filteredNote(res.Filtered, len(*rooms) > 0, me) + "\n")
			}
			if res.Earlier > 0 {
				n, cmd := res.Earlier, historyCommand(roomName)

				if len(res.EarlierRooms) > 0 {
					n, cmd = res.EarlierRooms[0].Count, historyCommand(res.EarlierRooms[0].Select)
				}
				buf.WriteString(node.NewHereNote(strings.SplitN(me, "@", 2)[0], n, cmd) + "\n")
			}
		}
		for _, e := range res.Entries {
			printEntry(buf, e, as, roomName == "")
		}
		if len(res.Waiting) > 0 {
			fmt.Fprintf(buf, "(%d stream(s) still being fetched from other machines)\n", len(res.Waiting))
		}
		if res.More > 0 {
			more := moreUnread(res)
			switch {
			case !q.AsSent:
				fmt.Fprintf(buf, "(%s: run a2p2 inbox again)\n", more)
			case *peek:
				fmt.Fprintf(buf, "(%s: --peek marks nothing, so run it without --peek to read on)\n", more)
			default:
				fmt.Fprintf(buf, "(%s: run the same command again to read them)\n", more)
			}
		}
		raw = buf.Bytes()
	}

	if _, err := c.stdout().Write(raw); err != nil {
		return err
	}
	if len(res.Entries) == 0 {
		if waitFor > 0 {
			return errWaitRanOut
		}
		return nil
	}
	if *peek {
		if hint := peekHint(res.Entries, me); hint != "" && !*c.json {
			fmt.Fprintln(c.stderr(), hint)
		}
		return nil
	}
	seen := localapi.SeenReq{Agent: me, Entries: res.SeenEntries()}
	return cl.Call(c.ctx, "seen", seen, nil)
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
	harness, _ := agentShell()
	n := node.AgentPageBytes(harness)
	q.MaxBytes, q.Ceiling, q.AsSent = n, n, true
}

var plainRoomName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

func filteredNote(filtered []localapi.RoomLevel, chosen bool, me string) string {
	const maxListed = 3
	var names, levels []string
	who := actorFlag(me)
	for _, r := range filtered[:min(len(filtered), maxListed)] {
		label := r.RoomLabel
		if label == "" {
			label = r.Room
		}
		what := "mail naming you, thread replies and @everyone"
		if r.Level == store.LevelNone {
			what = "new mail skipped"
		}
		names = append(names, fmt.Sprintf("%s is at level %s (%s)", display.EscapeDisplay(label), r.Level, what))
		name := r.RoomLabel
		if !plainRoomName.MatchString(name) {
			name = r.Room
		}
		levels = append(levels, fmt.Sprintf("a2p2 level %s --room %s all", who, name))
	}
	if extra := len(filtered) - len(names); extra > 0 {
		names = append(names, fmt.Sprintf("+%d more", extra))
	}
	if !chosen && len(filtered) > 1 {
		levels = []string{fmt.Sprintf("a2p2 level %s --all-rooms all", who)}
	}
	return fmt.Sprintf("%s. What was left out: a2p2 history --skipped %s. To get everything from now on: %s", strings.Join(names, ", "), who, strings.Join(levels, "; "))
}

func actorFlag(me string) string {
	if l := actingAgent(me); l != "" {
		return "--as " + display.EscapeDisplay(l)
	}
	return "--person"
}

// peekHint is the command that confirms what a peek showed: short ids, each
// with a short version only when the text is not the message's first.
func peekHint(es []localapi.Entry, me string) string {
	var args []string
	for _, e := range es {
		if strings.HasPrefix(e.Key, "q_") {
			continue
		}
		short := node.ShortKey
		if e.IDsFull {
			short = func(id string) string { return id }
		}
		arg := short(e.Key)
		if e.Version != "" && e.Version != e.Key {
			arg += "@" + short(e.Version)
		}
		args = append(args, arg)
	}
	if len(args) == 0 {
		return ""
	}
	return "peeked, nothing marked seen. After you have shown them, confirm with: a2p2 seen " + actorFlag(me) + " " + strings.Join(args, " ")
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
	case errors.As(err, &le) && le.Code == node.ErrorInternal:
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

func (c *cmd) threadWait(cl *localapi.Client, q localapi.InboxReq, wait time.Duration, as string, features []string) error {

	raw, res, err := c.guardedRead(cl, q, wait, features)
	if err != nil {
		return err
	}

	other := len(res.Entries) + res.More
	if *c.json {
		entries := res.ThreadEntries
		if entries == nil {
			entries = []localapi.Entry{}
		}
		if err := newJSONEncoder(c.stdout()).Encode(struct {
			Entries     []localapi.Entry `json:"entries"`
			OtherUnread int              `json:"other_unread"`
			ThreadNew   bool             `json:"thread_new"`
		}{entries, other, res.ThreadNew}); err != nil {
			return err
		}
	} else {

		buf := bytes.NewBuffer(raw[:0])
		for _, e := range res.ThreadEntries {
			printEntry(buf, e, as, false)
		}
		if !res.ThreadNew && !res.OtherNew {
			fmt.Fprintf(buf, "(nothing new in this thread after waiting %d s)\n", int(wait.Seconds()))
		}
		if other > 0 {
			fmt.Fprintf(buf, "(%d other unread message(s): run a2p2 inbox to read them)\n", other)
		}
		if _, err := c.stdout().Write(buf.Bytes()); err != nil {
			return err
		}
	}
	if !res.ThreadNew && !res.OtherNew {
		return errWaitRanOut
	}
	return nil
}
