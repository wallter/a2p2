package main

// a2p2 inbox: the unread messages of an agent, confirmed only after they are written; --peek, --thread and --levels mark nothing.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// historyCommand is the command the new-label note names: scoped to the
// room the inbox read, or, with every room, to the room the note names as
// holding earlier messages (D109).
func historyCommand(room string) string {
	if room == "" {
		return "a2p2 history --room ROOM"
	}
	return "a2p2 history --room " + node.EscapeDisplay(room)
}

func (c *cmd) inboxFilters(from, first *[]string) {
	c.selector("from", "only messages from this author, LABEL or LABEL@MACHINE (repeatable: any of them)", func(s string) {
		*from = append(*from, s)
	})
	c.selector("first", "only messages whose first word is WORD, a trailing colon optional, case-sensitive: DONE (repeatable: any of them)", func(s string) {
		*first = append(*first, s)
	})
}

func inbox(c *cmd, args []string) error {
	roomName := c.scopeFlag("room", "only this room")
	wait := c.fs.Int("wait", 0, "wait up to this many seconds (at most 604800, 7 days) for a message")
	limit := c.fs.Int("limit", 0, "at most this many entries")
	peek := c.fs.Bool("peek", false, "do not mark the entries as seen")
	thread := c.scopeFlag("thread", "show this message's thread (or the replies under it); marks nothing")
	after := c.scopeFlag("after", "only messages after ID (with --thread --wait, sets the wait baseline and prints the full thread)")
	var from, first []string
	c.inboxFilters(&from, &first)
	level := c.scopeFlag("level", "set all, addressed or none in --room (default every room), then read. Addressed includes messages naming the agent and room posts starting with @everyone")
	levels := c.fs.Bool("levels", false, "list subscription levels only (optionally in --room)")
	if err := c.fs.Parse(args); err != nil {
		return errUsage
	}
	if c.fs.NArg() > 0 {
		return usagef("a2p2 inbox [--room R] [--wait SECONDS] [--limit N] [--peek] [--thread ID] [--after ID] [--from LABEL] [--first WORD]: takes no arguments")
	}
	waitFor, err := inboxWait(*wait)
	if err != nil {
		return err
	}
	if err := notNegative("--limit", *limit); err != nil {
		return err
	}
	if *level != "" && (*thread != "" || *levels) {
		return flagError("--level sets the level and reads the inbox: leave out --thread and --levels")
	}
	filtered := *after != "" || len(from) > 0 || len(first) > 0
	if *levels && (*thread != "" || waitFor > 0 || *limit > 0 || filtered) {
		return flagError("--levels only lists subscriptions: leave out --thread, --wait, --limit, --after, --from and --first")
	}
	threadView := *thread != "" && waitFor == 0
	if threadView && (*roomName != "" || *limit > 0 || len(from) > 0 || len(first) > 0) {
		return flagError("for a thread view use --thread ID [--after ID]. Leave out --room, --limit, --from and --first")
	}
	// Reading marks the entries seen, which takes a question from the
	// person's list; --peek, --thread and --levels mark nothing. --level
	// sets a level, which only an agent has, even with --peek.
	marks := *level != "" || !*peek && *thread == "" && !*levels
	registration, err := c.registerActor("inbox", marks, !threadView && (filtered || *thread != ""))
	if err != nil {
		return err
	}
	me := registration.ID
	as := actingAgent(me)
	cl, err := c.client()
	if err != nil {
		return err
	}
	if *levels {
		var ls localapi.LevelResp
		return c.call("level", localapi.LevelReq{Agent: me, Room: *roomName}, &ls, func(out io.Writer) {
			for _, l := range ls.Levels {
				fmt.Fprintf(out, "%s\t%s\n", node.EscapeDisplay(l.RoomLabel), l.Level)
			}
		})
	}
	if threadView {
		var th localapi.Entries
		return c.call("thread", localapi.ThreadReq{Agent: me, ID: *thread, After: *after}, &th, func(out io.Writer) {
			for _, e := range th.Entries {
				printEntry(out, e, as)
			}
		})
	}
	if *thread != "" {
		q := localapi.InboxReq{Agent: me, Room: *roomName, Limit: *limit, After: *after, From: from, First: first, Thread: *thread}
		return c.threadWait(cl, q, waitFor, as, registration.Features)
	}
	// With --level the daemon sets the level before it reads, as the
	// MCP inbox does, so the page is the one the new level shows.
	raw, res, err := readInboxRide(c.ctx, cl, localapi.InboxReq{Agent: me, Room: *roomName, Limit: *limit, Level: *level, After: *after, From: from, First: first}, waitFor, waitRide{Any: *peek, Features: registration.Features})
	if err != nil {
		return err
	}
	// Build the output first and confirm only after it was written: if
	// stdout is broken the entries must stay unread.
	var buf strings.Builder
	if *c.json {
		buf.Write(raw)
	} else {
		for _, l := range res.Levels {
			fmt.Fprintf(&buf, "level %s in %s\n", l.Level, node.EscapeDisplay(l.RoomLabel))
		}
		if len(res.Entries) == 0 {
			none := "no unread messages"
			if filtered {
				none = "no matching unread messages"
			}
			if waitFor > 0 {
				// The wait ended by its time with nothing unread.
				fmt.Fprintf(&buf, "%s (waited %d s)\n", none, int(waitFor.Seconds()))
			} else {
				buf.WriteString(none + "\n")
			}
			if res.Earlier > 0 {
				n, cmd := res.Earlier, historyCommand(*roomName)
				// With every room read, the note names a room that
				// holds them, as a2p2 history --room shows it (D109).
				if len(res.EarlierRooms) > 0 {
					n, cmd = res.EarlierRooms[0].Count, historyCommand(res.EarlierRooms[0].Select)
				}
				buf.WriteString(node.NewHereNote(strings.SplitN(me, "@", 2)[0], n, cmd) + "\n")
			}
		}
		for _, e := range res.Entries {
			printEntry(&buf, e, as)
		}
		if len(res.Waiting) > 0 {
			fmt.Fprintf(&buf, "(%d stream(s) still being fetched from other machines)\n", len(res.Waiting))
		}
		if res.More > 0 {
			fmt.Fprintf(&buf, "(%d more unread: run a2p2 inbox again)\n", res.More)
		}
	}
	if _, err := io.WriteString(os.Stdout, buf.String()); err != nil {
		return err
	}
	if len(res.Entries) == 0 {
		if waitFor > 0 {
			return errWaitRanOut // the wait ran out with nothing that matched
		}
		return nil
	}
	if *peek {
		return nil
	}
	seen := localapi.SeenReq{Agent: me}
	for _, e := range res.Entries {
		seen.Entries = append(seen.Entries, localapi.SeenEntry{Key: e.Key, Version: e.Version})
	}
	return cl.Call(c.ctx, "seen", seen, nil)
}

// errWaitRanOut ends a command with exit status 3 and no message: --wait
// was given and ran out with nothing that matched (D117).
var errWaitRanOut = errors.New("the wait ran out")

// exitCode is the exit status of a command that ended with err: 0, 3 when
// a --wait ran out, 2 for a usage error or a refused request, else 1.
func exitCode(err error) int {
	var le *localapi.Error
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errWaitRanOut):
		return exitWaitRanOut
	case errors.As(err, &le) || errors.Is(err, errUsage):
		return 2
	}
	return 1
}

// exitWaitRanOut is the exit status of a --wait that found nothing.
const exitWaitRanOut = 3

// threadWait is `inbox --thread ID --wait N`: it waits for a message new to
// the thread or for other unread mail that passes the filters, then prints
// the thread as the thread view does, and how many other messages are
// unread. Nothing is marked seen. It ends with errWaitRanOut when neither came.
func (c *cmd) threadWait(cl *localapi.Client, q localapi.InboxReq, wait time.Duration, as string, features []string) error {
	// Nothing is marked seen, so a daemon that restarts is reconnected to
	// like a peek wait, from the baseline the first call fixed.
	_, res, err := readInboxRide(c.ctx, cl, q, wait, waitRide{Any: true, Features: features})
	if err != nil {
		return err
	}
	// The thread printed is the one the answer was decided on.
	other := len(res.Entries) + res.More
	if *c.json {
		entries := res.ThreadEntries
		if entries == nil {
			entries = []localapi.Entry{}
		}
		out, err := json.Marshal(struct {
			Entries     []localapi.Entry `json:"entries"`
			OtherUnread int              `json:"other_unread"`
			ThreadNew   bool             `json:"thread_new"`
		}{entries, other, res.ThreadNew})
		if err != nil {
			return err
		}
		if _, err := os.Stdout.Write(append(out, '\n')); err != nil {
			return err
		}
	} else {
		var buf strings.Builder
		for _, e := range res.ThreadEntries {
			printEntry(&buf, e, as)
		}
		if !res.ThreadNew && !res.OtherNew {
			fmt.Fprintf(&buf, "(nothing new in this thread after waiting %d s)\n", int(wait.Seconds()))
		}
		if other > 0 {
			fmt.Fprintf(&buf, "(%d other unread message(s): run a2p2 inbox to read them)\n", other)
		}
		if _, err := io.WriteString(os.Stdout, buf.String()); err != nil {
			return err
		}
	}
	if !res.ThreadNew && !res.OtherNew {
		return errWaitRanOut
	}
	return nil
}
