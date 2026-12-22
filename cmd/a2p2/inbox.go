package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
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

func (c *cmd) notFirstFilter(notFirst *[]string) {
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
	var from, first, notFirst []string
	c.inboxFilters(&from, &first)
	c.notFirstFilter(&notFirst)
	level := c.scopeFlag("level", "set all, addressed or none in --room (or --all-rooms for every room and the default for future rooms), then read. Addressed includes messages naming the agent and room posts starting with @everyone")
	allRooms := c.fs.Bool("all-rooms", false, "read every room (same as omitting --room), or with --level change every room and the default for future rooms")
	levels := c.fs.Bool("levels", false, "list subscription levels only (optionally in --room)")
	if err := c.fs.Parse(args); err != nil {
		return errUsage
	}
	if c.fs.NArg() > 0 {
		return usagef("a2p2 inbox [--room R | --all-rooms]... [--wait SECONDS] [--limit N] [--max-bytes N] [--peek] [--thread ID] [--after ID] [--from LABEL] [--first WORD] [--not-first WORD]: takes no arguments")
	}
	waitFor, err := inboxWait(*wait)
	if err != nil {
		return err
	}
	if err := notNegative("--limit", *limit); err != nil {
		return err
	}
	roomName, names := rooms.scope()
	if *allRooms && len(*rooms) > 0 {
		return flagError("use --room or --all-rooms, not both")
	}
	if len(names) > 0 && (*thread != "" || *level != "" || *levels) {
		return flagError("use at most one --room with --thread, --level or --levels")
	}
	if *maxBytes != 0 {
		if *maxBytes < node.MinInboxBytes || *maxBytes > node.MaxInboxBytes {
			return flagError(fmt.Sprintf("--max-bytes takes 0 or %d to %d", node.MinInboxBytes, node.MaxInboxBytes))
		}
		if *levels {
			return flagError("--max-bytes cannot be combined with --levels")
		}
		if *thread != "" && waitFor > 0 {
			return flagError("--max-bytes cannot be combined with --thread --wait")
		}
	}
	if *level != "" && (*thread != "" || *levels) {
		return flagError("--level sets the level and reads the inbox: leave out --thread and --levels")
	}
	if *level != "" && roomName == "" && !*allRooms {
		return flagError("setting level requires --room ROOM, or pass --all-rooms to change every room and the default for future rooms")
	}
	filtered := *after != "" || len(from) > 0 || len(first) > 0 || len(notFirst) > 0
	if *levels && (*thread != "" || waitFor > 0 || *limit > 0 || filtered) {
		return flagError("--levels only lists subscriptions: leave out --thread, --wait, --limit, --after, --from, --first and --not-first")
	}
	threadView := *thread != "" && waitFor == 0
	if threadView && (len(*rooms) > 0 || *allRooms || *limit > 0 || len(from) > 0 || len(first) > 0 || len(notFirst) > 0) {
		return flagError("for a thread view use --thread ID [--after ID] [--max-bytes N]. Leave out --room, --all-rooms, --limit, --from, --first and --not-first")
	}

	marks := *level != "" || !*peek && *thread == "" && !*levels
	registration, err := c.registerActor("inbox", marks)
	if err != nil {
		return err
	}
	if *level != "" && *allRooms {
		if err := localapi.RequireFeatures(registration.Features, localapi.FeatureDefaultLevel); err != nil {
			return err
		}
	}
	me := registration.ID
	as := actingAgent(me)
	cl, err := c.client()
	if err != nil {
		return err
	}
	if *levels {
		var ls localapi.LevelResp
		return c.call("level", localapi.LevelReq{Agent: me, Room: roomName}, &ls, func(out io.Writer) {
			for _, l := range ls.Levels {
				fmt.Fprintf(out, "%s\t%s\n", display.EscapeDisplay(l.RoomLabel), l.Level)
			}
		})
	}
	if threadView {
		if *maxBytes > 0 {
			if err := localapi.RequireFeatures(registration.Features, localapi.FeatureThreadMaxBytes); err != nil {
				return err
			}
		}
		var th localapi.Entries
		return c.call("thread", localapi.ThreadReq{Agent: me, ID: *thread, After: *after, MaxBytes: *maxBytes}, &th, func(out io.Writer) {
			for _, e := range th.Entries {
				printEntry(out, e, as, false)
			}
			if th.More && len(th.Entries) > 0 {
				last := th.Entries[len(th.Entries)-1]
				fmt.Fprintf(out, "(more in thread: run a2p2 inbox %s --thread %s --after %s --max-bytes %d)\n",
					actorFlag(me), display.EscapeDisplay(*thread), entryID(last), *maxBytes)
			}
		})
	}
	if *thread != "" {
		q := localapi.InboxReq{Agent: me, Room: roomName, Limit: *limit, After: *after, From: from, First: first, NotFirst: notFirst, Thread: *thread}
		return c.threadWait(cl, q, waitFor, as, registration.Features)
	}

	q := localapi.InboxReq{Agent: me, Room: roomName, Rooms: names, MaxBytes: *maxBytes, Limit: *limit, Level: *level, After: *after, From: from, First: first, NotFirst: notFirst}
	if !c.flagSet("max-bytes") {
		agentPage(&q)
	}
	ride := waitRide{Any: *peek, Features: registration.Features, TextOnly: !*c.json}
	var reader rawClient = cl
	if len(q.Rooms) > 0 && waitFor > 0 {
		guard := &versionGuard{cl: cl}
		if err := guard.check(c.ctx); err != nil {
			return err
		}
		reader = guard
	}
	raw, res, err := readInboxRide(c.ctx, reader, q, waitFor, ride)
	if err != nil {
		return err
	}

	if !*c.json {
		buf := bytes.NewBuffer(raw[:0])
		for _, l := range res.Levels {
			fmt.Fprintf(buf, "level %s in %s\n", l.Level, display.EscapeDisplay(l.RoomLabel))
		}
		if *allRooms && len(res.Levels) > 0 {
			fmt.Fprintf(buf, "default level for new rooms: %s\n", *level)
		}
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
			switch {
			case !q.AsSent:
				fmt.Fprintf(buf, "(%d more unread: run a2p2 inbox again)\n", res.More)
			case *peek:
				fmt.Fprintf(buf, "(%d more unread: --peek marks nothing, so run it without --peek to read on)\n", res.More)
			default:
				fmt.Fprintf(buf, "(%d more unread: run the same command again to read them)\n", res.More)
			}
		}
		raw = buf.Bytes()
	}

	if _, err := os.Stdout.Write(raw); err != nil {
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
			fmt.Fprintln(os.Stderr, hint)
		}
		return nil
	}
	seen := localapi.SeenReq{Agent: me, Entries: res.SeenEntries()}
	return cl.Call(c.ctx, "seen", seen, nil)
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

func peekHint(es []localapi.Entry, me string) string {
	var args []string
	for _, e := range es {
		if e.Version != "" && !strings.HasPrefix(e.Key, "q_") {
			args = append(args, e.Key+"@"+e.Version)
		}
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

	raw, res, err := readInboxRide(c.ctx, cl, q, wait, waitRide{Any: true, Features: features})
	if err != nil {
		return err
	}

	other := len(res.Entries) + res.More
	if *c.json {
		entries := res.ThreadEntries
		if entries == nil {
			entries = []localapi.Entry{}
		}
		if err := newJSONEncoder(os.Stdout).Encode(struct {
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
		if _, err := os.Stdout.Write(buf.Bytes()); err != nil {
			return err
		}
	}
	if !res.ThreadNew && !res.OtherNew {
		return errWaitRanOut
	}
	return nil
}
