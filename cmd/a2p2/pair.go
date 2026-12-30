package main

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/wire"
)

func allowPair(c *cmd, args []string) error {
	if err := c.parseWords(args, 1); err != nil {
		return err
	}
	if c.fs.NArg() != 1 {
		return usagef("a2p2 allow pair COMPUTER: name a known computer")
	}
	if err := c.personAtTerminal("allow pair"); err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	req := localapi.PairReq{Computer: c.fs.Arg(0)}
	var offer localapi.PairOfferResp
	if err := cl.Call(c.ctx, "allow/pair/offer", req, &offer); err != nil {
		return err
	}
	for line := range strings.SplitSeq(offer.Text, "\n") {
		fmt.Fprintln(c.stderr(), display.EscapeDisplay(line))
	}
	if !c.askYes("Pair these computers? Type yes: ") {
		return errors.New("nothing allowed")
	}
	req.Text = offer.Text
	var p localapi.Permission
	return c.call("allow/pair", req, &p, func(out io.Writer) {
		fmt.Fprintf(out, "Given: %s.\nRun a2p2 allow pair on the other computer too. a2p2 allow list shows the pairing and a2p2 allow stop ends it.\n", display.EscapeDisplay(p.Title))
	})
}

func shareRoom(c *cmd, room, computer string) error {
	by, err := c.agentName()
	if err != nil {
		return err
	}
	var res localapi.ShareRoomResp
	return c.call("room/share", localapi.ShareRoomReq{By: by, Room: room, Computer: computer}, &res, func(out io.Writer) {
		fmt.Fprintln(out, "Pass this to the agent on the paired computer. It can join as a member with retained history within 10 minutes.")
		fmt.Fprintln(out, shellLine([]string{"a2p2", "room", "accept", res.Reference}))
	})
}

func acceptRoom(c *cmd, reference string) error {
	by, err := c.agentName()
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	req := localapi.AcceptRoomReq{By: by, Reference: reference, WaitMS: time.Minute.Milliseconds()}
	var res localapi.AcceptResp
	raw, err := cl.CallRaw(c.ctx, "room/accept", req, &res)
	if err != nil {
		return err
	}
	switch res.State {
	case wire.JoinStateRefused, wire.JoinStateExpired, wire.JoinStateRemoved:
		return refusal(node.ErrorNotAllowed, "%s", display.EscapeDisplay(node.JoinRefusedText(res.Reason)))
	case node.JoinLimited:
		return refusal(node.ErrorRateLimited, "the sharing computer is busy. Run a2p2 room accept again with the same reference in %s", time.Duration(res.RetryMS)*time.Millisecond)
	}
	return c.writeReply(raw, func(out io.Writer) {
		if res.State == wire.JoinStateSigned {
			fmt.Fprintln(out, joinText(res, ""))
			return
		}
		fmt.Fprintln(out, "Still joining. Check a2p2 status or run a2p2 room accept again with the same reference.")
	})
}
