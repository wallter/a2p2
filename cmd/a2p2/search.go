package main

// a2p2 search: the messages whose text holds a word, in one room or every room; nothing is marked seen.

import (
	"fmt"
	"os"

	"github.com/wallter/a2p2/internal/localapi"
)

// search finds the messages whose text holds TEXT, a case-insensitive
// substring: the newest limit of them, newest last as history prints. It
// reads what this machine may read and marks nothing seen.
func search(c *cmd, args []string) error {
	roomName := c.fs.String("room", "", "room label or id (default: every room)")
	n := c.fs.Int("n", 50, "how many messages")
	if err := c.fs.Parse(permute(c.fs, args)); err != nil {
		return errUsage
	}
	if c.fs.NArg() != 1 {
		return usagef("a2p2 search TEXT [--room R] [-n N]: one word, in every room unless --room")
	}
	if err := notNegative("-n", *n); err != nil {
		return err
	}
	me, err := c.who("search", false)
	if err != nil {
		return err
	}
	as := actingAgent(me)
	word := c.fs.Arg(0)
	req := localapi.HistoryReq{Agent: me, Room: *roomName, Limit: *n, Match: word}
	var res localapi.Entries
	return c.call("history", req, &res, func() {
		if len(res.Entries) == 0 {
			fmt.Printf("No message holds %q.\n", word)
			return
		}
		for _, e := range res.Entries {
			printEntry(os.Stdout, e, as)
		}
	})
}
