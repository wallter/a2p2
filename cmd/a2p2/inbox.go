package main

// a2p2 inbox: the unread messages of an agent, confirmed only after they are written; --peek, --thread and --levels mark nothing.

import (
	"fmt"
	"io"
	"os"
	"strings"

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

func inbox(c *cmd, args []string) error {
	roomName := c.fs.String("room", "", "only this room")
	wait := c.fs.Int("wait", 0, "wait up to this many seconds (at most 604800, 7 days) for a message")
	limit := c.fs.Int("limit", 0, "at most this many entries")
	peek := c.fs.Bool("peek", false, "do not mark the entries as seen")
	thread := c.fs.String("thread", "", "show this message's thread (or the replies under it); marks nothing")
	level := c.fs.String("level", "", "set the acting agent's level in --room, or every room, then read: all; addressed, only messages whose --to names it; or none")
	levels := c.fs.Bool("levels", false, "show the acting agent's level in each room")
	if err := c.fs.Parse(args); err != nil {
		return errUsage
	}
	if c.fs.NArg() > 0 {
		return usagef("a2p2 inbox [--room R] [--wait SECONDS] [--limit N] [--peek] [--thread ID]: takes no arguments")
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
	// Reading marks the entries seen, which takes a question from the
	// person's list; --peek, --thread and --levels mark nothing. --level
	// sets a level, which only an agent has, even with --peek.
	marks := *level != "" || !*peek && *thread == "" && !*levels
	me, err := c.who("inbox", marks)
	if err != nil {
		return err
	}
	as := actingAgent(me)
	cl, err := c.client()
	if err != nil {
		return err
	}
	if *levels {
		var ls localapi.LevelResp
		return c.call("level", localapi.LevelReq{Agent: me, Room: *roomName}, &ls, func() {
			for _, l := range ls.Levels {
				fmt.Printf("%s\t%s\n", node.EscapeDisplay(l.RoomLabel), l.Level)
			}
		})
	}
	if *thread != "" {
		var th localapi.Entries
		return c.call("thread", localapi.ThreadReq{Agent: me, ID: *thread}, &th, func() {
			for _, e := range th.Entries {
				printEntry(os.Stdout, e, as)
			}
		})
	}
	// With --level the daemon sets the level before it reads, as the
	// MCP inbox does, so the page is the one the new level shows.
	raw, res, err := readInbox(c.ctx, cl, localapi.InboxReq{Agent: me, Room: *roomName, Limit: *limit, Level: *level}, waitFor)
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
			if waitFor > 0 {
				// The wait ended by its time with nothing unread.
				fmt.Fprintf(&buf, "no unread messages (waited %d s)\n", int(waitFor.Seconds()))
			} else {
				buf.WriteString("no unread messages\n")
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
	if *peek || len(res.Entries) == 0 {
		return nil
	}
	seen := localapi.SeenReq{Agent: me}
	for _, e := range res.Entries {
		seen.Entries = append(seen.Entries, localapi.SeenEntry{Key: e.Key, Version: e.Version})
	}
	return cl.Call(c.ctx, "seen", seen, nil)
}
