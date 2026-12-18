package main

import (
	"fmt"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func search(c *cmd, args []string) error {
	roomName := c.scopeFlag("room", "room label or id (default: every room)")
	n := c.fs.Int("n", 50, fmt.Sprintf("how many messages (max %d)", node.MaxHistory))
	if err := c.fs.Parse(permute(c.fs, args)); err != nil {
		return errUsage
	}
	if c.fs.NArg() != 1 {
		return usagef("a2p2 search TEXT [--room R] [-n N]: one word, in every room unless --room")
	}
	if err := notNegative("-n", *n); err != nil {
		return err
	}
	me, err := c.optionalWho("search", false)
	if err != nil {
		return err
	}
	warnHistoryLimit(*n)
	word := c.fs.Arg(0)
	req := localapi.HistoryReq{Agent: me, Room: *roomName, Limit: *n, Match: word}
	return showHistory(c, req, true)
}
