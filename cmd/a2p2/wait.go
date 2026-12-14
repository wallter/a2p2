package main

// a2p2 wait: wait for unread mail without reading or confirming it (D118).

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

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
// messages passing the filters that are newer than the newest an earlier
// wait reported, with exit 3 when the time runs out. It reconnects to a
// daemon that stops meanwhile and marks nothing seen.
func waitCmd(c *cmd, args []string) error {
	roomName := c.fs.String("room", "", "only this room")
	wait := c.fs.Int("wait", waitDefault, "wait up to this many seconds (at most 604800, 7 days)")
	var from, first multi
	c.fs.Var(&from, "from", "only messages from this author, LABEL or LABEL@MACHINE (repeatable: any of them)")
	c.fs.Var(&first, "first", "only messages whose first word is WORD, a trailing colon optional, case-sensitive: DONE (repeatable: any of them)")
	if err := c.fs.Parse(args); err != nil {
		return errUsage
	}
	if c.fs.NArg() > 0 {
		return usagef("a2p2 wait --as LABEL [--wait SECONDS] [--room R] [--from LABEL] [--first WORD]: takes no arguments")
	}
	waitFor, err := inboxWait(*wait)
	if err != nil {
		return err
	}
	if waitFor == 0 {
		return flagError("--wait takes 1 to 604800 seconds")
	}
	me, err := c.who("wait", false)
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	label := strings.SplitN(me, "@", 2)[0]
	q := localapi.InboxReq{Agent: me, Room: *roomName, From: from, First: first, WaitMark: true}
	_, res, err := readInboxRide(c.ctx, cl, q, waitFor, waitRide{Any: true, Forever: true})
	if err != nil {
		if c.ctx.Err() == nil && localapi.RefusalOf(err).Code == node.ErrorUnavailable {
			// Reconnecting failed for the whole remaining time: exit 2.
			return &localapi.Error{Msg: "the daemon could not be reached for the rest of the wait: " + err.Error(), Code: node.ErrorUnavailable, Retryable: true}
		}
		return err
	}
	if len(res.Entries) == 0 {
		fmt.Printf("no new unread messages for %s (waited %d s)\n", node.EscapeDisplay(label), int(waitFor.Seconds()))
		return errWaitRanOut
	}
	newest := res.Entries[len(res.Entries)-1]
	if res.Newest != nil {
		newest = *res.Newest
	}
	n := len(res.Entries) + res.More
	line := waitLine(newest.Text)
	if *c.json {
		type who struct {
			ID        string `json:"id"`
			From      string `json:"from"`
			FirstLine string `json:"first_line"`
		}
		out, err := json.Marshal(struct {
			Unread int `json:"unread"`
			Newest who `json:"newest"`
		}{n, who{shownIDOf(newest, newest.ID), node.EscapeDisplay(newest.From), line}})
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(append(out, '\n'))
		return err
	}
	_, err = io.WriteString(os.Stdout, fmt.Sprintf("%d unread for %s (newest %s from %s: %q); read them with your inbox tool or a2p2 inbox --as %s\n",
		n, node.EscapeDisplay(label), shownIDOf(newest, newest.ID), node.EscapeDisplay(newest.From), line, node.EscapeDisplay(label)))
	return err
}

// waitLine is the first line of text, at most waitFirstLine characters, escaped for display.
func waitLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	if r := []rune(line); len(r) > waitFirstLine {
		line = string(r[:waitFirstLine]) + "…"
	}
	return node.EscapeDisplay(line)
}
