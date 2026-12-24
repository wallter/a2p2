package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

type replyResp struct {
	localapi.SendResp
	Handled       string `json:"handled,omitempty"`
	HandledReport string `json:"handled_report,omitempty"`
}

func replyCmd(c *cmd, args []string) error {
	var clientRef string
	c.fs.Func("client-ref", "reuse this `KEY` to retry the same text reply within 30 days (1 to 128 printable ASCII bytes, no files)", func(key string) error {
		if key == "" || clientRef != "" {
			return errors.New("give one nonempty key per reply")
		}
		clientRef = key
		return nil
	})
	var to names
	var files multi
	c.fs.Var(&to, "to", "send to these instead of the author (repeatable, or a,b), or everyone alone")
	all := c.fs.Bool("all", false, "send to everybody in the thread, the same as --to all")
	c.fs.Var(&files, "file", "attach this file (repeatable, at most 8)")
	if err := c.parseWithText(args); err != nil {
		return err
	}

	everyone := slices.Contains(to.multi, node.Everyone)
	if *all {
		if len(to.multi) > 0 {
			return flagError("--all and --to cannot be combined")
		}
		to.multi = multi{node.All}
	}
	switch {
	case clientRef != "" && len(files) != 0:
		return flagError("--client-ref cannot be combined with --file")
	case everyone && len(to.multi) != 1:
		return flagError("--to everyone must be the only --to")
	case c.fs.NArg() == 0:
		return usagef("a2p2 reply [flags] ID TEXT (or text on stdin): give the message ID to reply to and the reply text")
	}

	id := strings.TrimSpace(c.fs.Arg(0))
	if id == "" || id == "-" {
		return usagef("a2p2 reply [flags] ID TEXT (or text on stdin): give the message ID first")
	}
	if err := resolveSendFiles(files, false); err != nil {
		return err
	}
	text, _, err := c.readSendText(strings.Join(c.fs.Args()[1:], " "), nil, false)
	if err != nil {
		return err
	}
	if strings.TrimSpace(text) == "" {
		if len(files) > 0 {
			return usagef("a file goes with a reply's text: a2p2 reply --file PATH ID \"what it is\"")
		}
		return usagef("a2p2 reply [flags] ID TEXT (or text on stdin): the reply needs text")
	}

	registration, err := c.registerActor("reply", true)
	if err != nil {
		return err
	}
	me := registration.ID
	cl, err := c.client()
	if err != nil {
		return err
	}
	req := localapi.SendReq{Agent: me, Text: text, To: to.multi, Names: true, ReplyTo: id, Files: files, ClientRef: clientRef}
	var m localapi.SendResp
	if err := cl.Call(c.ctx, "send", req, &m); err != nil {
		return err
	}
	out := replyResp{SendResp: m}
	switch {
	case m.State == node.RequestDeclined:
		out.HandledReport = "not sent: file request was declined"
	case m.State == node.RequestWaiting:
		out.HandledReport = "not sent: file request awaits approval; after a2p2 confirm " + m.Request + ", run " + ackCmdHint(me, id)
	case m.Already && m.ParentEdited:
		// A retry reports too, unless the message has changed since it may have
		// been answered: ack would then report a text the reply never saw.
		out.HandledReport = "not sent: the original has changed; read it, then run " + ackCmdHint(me, id) + " if it needs a handled report"
	default:
		out.Handled, out.HandledReport = replyAck(c.ctx, cl, me, id)
	}
	if *c.json {
		return writeJSON(c.stdout(), out)
	}
	sout := replyOutput{w: c.stdout()}
	c.printSent(&sout, req, m)
	if sout.err != nil {
		return sout.err
	}
	if out.HandledReport != "" {
		fmt.Fprintln(c.stderr(), "handled report "+display.EscapeDisplay(out.HandledReport))
	}
	return nil
}

func ackCmdHint(agent, id string) string {
	if label := actingAgent(agent); label != "" {
		return "a2p2 ack --as " + label + " " + id
	}
	return "a2p2 ack " + id
}

// replyAck reports the message handled. It returns the report's ID, or why
// there is none.
func replyAck(ctx context.Context, cl *localapi.Client, agent, id string) (handled, problem string) {
	var r localapi.AckResp
	err := cl.Call(ctx, "ack", localapi.AckReq{Agent: agent, ID: id}, &r)
	problem, _ = localapi.HandledProblem(err, "unknown: the daemon did not confirm the handled report; run "+ackCmdHint(agent, id)+" to check or retry")
	return r.Handled, problem
}
