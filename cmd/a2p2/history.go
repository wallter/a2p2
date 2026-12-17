package main

import (
	"fmt"
	"io"

	"github.com/wallter/a2p2/internal/localapi"
)

func history(c *cmd, args []string) error {
	roomName := c.scopeFlag("room", "room label or id (default: local)")
	n := c.fs.Int("n", 50, "how many messages")
	before := c.scopeFlag("before", "only messages before this message id")
	skipped := c.fs.Bool("skipped", false, "only what the acting agent's level kept out of its inbox (every room unless --room)")
	if err := c.fs.Parse(permute(c.fs, args)); err != nil {
		return errUsage
	}
	word := ""
	switch c.fs.NArg() {
	case 0:
	case 1:
		word = c.fs.Arg(0)
	default:
		return usagef("a2p2 history [TEXT] [--room R] [-n N] [--before ID] [--skipped]: one word to search for, as a2p2 search")
	}
	if err := notNegative("-n", *n); err != nil {
		return err
	}
	if word != "" && *skipped {
		return usagef("a2p2 history TEXT does not combine with --skipped: search reads what a read shows")
	}

	me, err := c.who("history", false)
	if err != nil {
		return err
	}
	req := localapi.HistoryReq{Agent: me, Room: *roomName, Limit: *n, Before: *before, Skipped: *skipped, Match: word}
	return showHistory(c, req, word != "")
}

func showHistory(c *cmd, req localapi.HistoryReq, searching bool) error {
	as := actingAgent(req.Agent)
	var res localapi.Entries
	return c.call("history", req, &res, func(out io.Writer) {
		if len(res.Entries) == 0 {
			if searching {
				fmt.Fprintf(out, "No message holds %q.\n", req.Match)
				return
			}
			fmt.Fprintln(out, "No messages in this part of the room history.")
		}
		for _, e := range res.Entries {
			printEntry(out, e, as)
		}
	})
}
