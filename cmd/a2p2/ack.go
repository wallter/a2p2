package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func ack(c *cmd, args []string) error {
	if err := c.fs.Parse(permute(c.fs, args)); err != nil {
		return errUsage
	}
	ids := c.fs.Args()
	if len(ids) == 0 {
		return usagef("a2p2 ack ID...: the ids of messages you read in inbox; ack reports them handled and takes no note (to say something, run a2p2 send --reply-to ID TEXT)")
	}
	// Of several arguments, each must look like an id, so that a note after
	// the id is refused before anything is reported.
	if len(ids) > 1 && slices.ContainsFunc(ids, func(id string) bool { return !looksLikeID(id) }) {
		return usagef("a2p2 ack ID...: ack takes only message IDs and no note; to say something, run a2p2 send --reply-to ID TEXT")
	}
	me, err := c.who("ack", true)
	if err != nil {
		return err
	}
	if len(ids) > 1 {
		return ackEach(c, me, ids)
	}
	var r localapi.AckResp
	return c.call("ack", localapi.AckReq{Agent: me, ID: ids[0]}, &r, func(out io.Writer) { fmt.Fprintln(out, ackText(r)) })
}

func looksLikeID(s string) bool {
	return len(s) >= node.MinIDPrefix && core.IsLowerHex(strings.ToLower(s))
}

// ackEach reports every id it can, one line each, and then fails with the
// ids the daemon refused. It stops at once if the daemon cannot be asked.
func ackEach(c *cmd, me string, ids []string) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	var refused *localapi.Error
	var reasons []string
	for _, id := range ids {
		var r localapi.AckResp
		err := cl.Call(c.ctx, "ack", localapi.AckReq{Agent: me, ID: id}, &r)
		var le *localapi.Error
		switch {
		case errors.As(err, &le) && le.Code != node.ErrorUnavailable:
			if refused == nil {
				refused = le
			}
			reasons = append(reasons, id+": "+le.Msg)
			continue
		case err != nil:
			return err
		}
		if *c.json {
			err = newJSONEncoder(os.Stdout).Encode(struct {
				ID string `json:"id"`
				localapi.AckResp
			}{id, r})
		} else {
			_, err = fmt.Fprintln(os.Stdout, id, ackText(r))
		}
		if err != nil {
			return err
		}
	}
	if refused == nil {
		return nil
	}
	all := *refused
	all.Msg = strings.Join(reasons, "; ")
	return &all
}

func ackText(r localapi.AckResp) string {
	if r.Already {
		return "already reported handled, report " + node.ShortID(r.Handled)
	}
	return "handled, report " + node.ShortID(r.Handled)
}
