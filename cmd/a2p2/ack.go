package main

import (
	"fmt"
	"io"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func ack(c *cmd, args []string) error {
	if err := c.fs.Parse(permute(c.fs, args)); err != nil {
		return errUsage
	}
	if c.fs.NArg() > 1 {
		return usagef("a2p2 ack ID: ack takes only the message ID and no note; to say something, run a2p2 send --reply-to ID TEXT")
	}
	if c.fs.NArg() != 1 {
		return usagef("a2p2 ack ID: the id of a message you read in inbox; ack reports it handled and takes no note (to say something, run a2p2 send --reply-to ID TEXT)")
	}
	me, err := c.who("ack", true)
	if err != nil {
		return err
	}
	var r localapi.AckResp
	return c.call("ack", localapi.AckReq{Agent: me, ID: c.fs.Arg(0)}, &r, func(out io.Writer) { fmt.Fprintln(out, ackText(r)) })
}

func ackText(r localapi.AckResp) string {
	if r.Already {
		return "already reported handled, report " + node.ShortID(r.Handled)
	}
	return "handled, report " + node.ShortID(r.Handled)
}
