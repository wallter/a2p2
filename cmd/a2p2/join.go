package main

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func join(c *cmd, args []string) error {
	noWait := c.fs.Bool("no-wait", false, "do not wait for the admin machine's person")
	if err := c.fs.Parse(permute(c.fs, args)); err != nil || c.fs.NArg() > 1 {
		return usagef("a2p2 join [TOKEN] [--no-wait]: one invite (starting with a2p2:), not several")
	}
	token := c.fs.Arg(0)
	if c.asAgent() {
		cl, err := c.client()
		if err != nil {
			return err
		}
		if ok, err := allowedJoin(c, cl, token, *noWait); ok {
			return err
		}
	}
	if token == "" || token == "-" {
		prompt := ""
		if !c.asAgent() {
			prompt = "Paste the full invite starting with a2p2: "
		}
		token = c.ask(prompt)
		if token == "" && !*c.json {
			return usagef("run a2p2 join in a terminal and paste the full invite starting with a2p2:")
		}
	}

	if _, err := core.DecodeToken(token); errors.Is(err, core.ErrTokenPrefix) {
		if _, err := core.DecodeToken(core.TokenPrefix + token); err == nil {
			token = core.TokenPrefix + token
		}
	}
	if _, err := core.DecodeToken(token); err != nil {

		return errors.New("an invite starts with a2p2: and is one line; paste all of it")
	}
	var pv localapi.PreviewResp
	cl, err := c.client()
	if err != nil {
		return err
	}
	if err := needNet(c, cl); err != nil {
		return err
	}
	if err := cl.Call(c.ctx, "room/join", localapi.JoinReq{Token: token}, &pv); err != nil {
		return err
	}
	fmt.Fprintln(c.stderr(), previewText(pv))
	if pv.Member {
		fmt.Fprintln(c.stderr(), "This machine is a member already: approving fetches the room's log and changes nothing.")
	}
	if c.asAgent() {
		return errors.New("only a person can do this, at a terminal; ask yours to run: a2p2 join, and paste the invite " +
			"(an invite is a secret: pasted, it stays out of the shell's history)")
	}
	if !c.askYes("Join on these terms? Type yes: ") {
		return errors.New("not joined")
	}
	if !*noWait {
		fmt.Fprintln(c.stderr(), "Waiting for approval. Run a2p2 confirm on the admin machine; it shows a fingerprint that must be this one:")
		st, err := cl.BriefStatus(c.ctx)
		if err != nil {
			return err
		}
		fmt.Fprintln(c.stderr(), "  "+node.Fingerprint(st.Node))
	}
	return acceptAndWait(c, cl, localapi.AcceptReq{Token: token, Preview: pv.Preview}, *noWait, func(o localapi.AcceptResp) string {
		return joinTokenTextLabeled(o, pv.Room.Label)
	})
}

func joinTokenText(o localapi.AcceptResp) string {
	return joinTokenTextLabeled(o, "")
}

func joinTokenTextLabeled(o localapi.AcceptResp, label string) string {
	if o.State == "signed" {

		room := display.EscapeDisplay(o.Room)
		if label != "" {
			room = fmt.Sprintf("\"%s\" (%s)", display.Isolate(display.EscapeDisplay(label)), room)
		}
		note := ""
		if o.Note != "" {
			note = " " + display.EscapeDisplay(o.Note)
		}
		return approvalText(fmt.Sprintf("joined room %s as %s.%s", room, display.EscapeDisplay(o.Role), note), "  ")
	}
	return joinTokenOutcomeText(o)
}

func joinTokenOutcomeText(o localapi.AcceptResp) string {
	if o.State == "accepted" {
		return joinPendingText
	}
	return display.EscapeDisplay(o.State) + ": " + display.EscapeDisplay(o.Reason)
}

const joinPendingText = "Accepted here. Waiting for the admin's approval; the daemon keeps checking. " +
	"`a2p2 room list` shows the room once it is approved, or run this join again, without --no-wait, to wait here."

func acceptAndWait(c *cmd, cl *localapi.Client, req localapi.AcceptReq, noWait bool, text func(localapi.AcceptResp) string) error {
	return waitJoin(c, noWait, func(waitMS int64, o *localapi.AcceptResp) ([]byte, error) {
		req.WaitMS = waitMS
		return cl.CallRaw(c.ctx, "room/join/accept", req, o)
	}, text)
}

func waitJoin(c *cmd, noWait bool, accept func(waitMS int64, o *localapi.AcceptResp) ([]byte, error), text func(localapi.AcceptResp) string) error {
	waitMS := int64(60000)
	if noWait {
		waitMS = 0
	}
	began := joinNow()
	deadline := began.Add(30 * time.Minute)
	said := 0
	for {

		if m := int(joinNow().Sub(began) / time.Minute); m > said && !*c.json {
			said = m
			fmt.Fprintf(c.stderr(), "still waiting for the admin machine's person (%d min); stopping here is safe: "+
				"the daemon keeps checking, and a2p2 room list shows the room once it is approved\n", m)
		}
		var o localapi.AcceptResp
		raw, err := accept(waitMS, &o)
		if err != nil {
			return err
		}
		if o.State != "accepted" || noWait || joinNow().After(deadline) {
			return c.writeReply(raw, func(out io.Writer) { fmt.Fprintln(out, text(o)) })
		}
	}
}

func previewText(pv localapi.PreviewResp) string {
	hist := "without earlier history"
	if pv.History {
		hist = "with earlier history"
	}
	return approvalText(fmt.Sprintf("Invite to room \"%s\" (%s), as %s, %s, from admin machine %s; expires %s.",
		display.Isolate(display.EscapeDisplay(pv.Room.Label)), display.EscapeDisplay(pv.Room.ID), pv.Role, hist, short(pv.Admin), clock(pv.Expires)), "  ")
}

var joinNow = time.Now
