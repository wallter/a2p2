package main

import (
	"context"
	"errors"
	"fmt"
	"io"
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

type replyFilesResp struct {
	localapi.SendFilesResp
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
	allowSecret := c.fs.Bool("allow-secret", false, "send text the secret check refused (a false positive only)")
	var to, files multi
	c.fs.Var(&to, "to", "override thread recipients (repeatable), or everyone alone")
	all := c.fs.Bool("all", false, "address also those the thread names who have not posted in it")
	c.fs.Var(&files, "file", "attach this file (repeatable, at most 8)")
	if err := c.fs.Parse(knownFlagsFirst(c.fs, args)); err != nil {
		return errUsage
	}

	everyone := slices.Contains(to, node.Everyone)
	if *all {
		if len(to) > 0 {
			return flagError("--all and --to cannot be combined")
		}
		to = multi{node.All}
	}
	switch {
	case clientRef != "" && len(files) != 0:
		return flagError("--client-ref cannot be combined with --file")
	case everyone && len(to) != 1:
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
	req := localapi.SendReq{Agent: me, Text: text, To: to, ReplyTo: id, Thread: true, Files: files, ClientRef: clientRef, AllowSecret: *allowSecret}
	if err := localapi.RequireFeatures(registration.Features, req.Needs()...); err != nil {
		return err
	}
	if len(files) > 0 {
		var w localapi.SendFilesResp
		if err := cl.Call(c.ctx, "send", req, &w); err != nil {
			return err
		}
		out := replyFilesResp{SendFilesResp: w}
		var ackAlready bool
		switch w.State {
		case node.RequestSent:
			out.Handled, out.HandledReport, ackAlready = replyAck(c.ctx, cl, me, id)
		case node.RequestDeclined:
			out.HandledReport = "not sent: file request was declined"
		default:
			out.HandledReport = "not sent: file request awaits approval; after a2p2 confirm " + w.Request + ", run " + ackCmdHint(me, id)
		}
		if *c.json {
			return writeJSON(c.stdout(), out)
		}
		sout := replyOutput{w: c.stdout()}
		printSendFiles(&sout, w)
		if sout.err != nil {
			return sout.err
		}
		c.printSendFilesNotices(to, w, false)
		printReplyHandled(c.stderr(), out.Handled, out.HandledReport, ackAlready)
		return nil
	}

	var m localapi.SendResp
	if err := cl.Call(c.ctx, "send", req, &m); err != nil {
		return err
	}
	out := replyResp{SendResp: m}
	var ackAlready bool
	// A retry reports too, unless the message has changed since it may have
	// been answered: ack would then report a text the reply never saw.
	if m.Already && m.ParentEdited {
		out.HandledReport = "not sent: the original has changed; read it, then run " + ackCmdHint(me, id) + " if it needs a handled report"
	} else {
		out.Handled, out.HandledReport, ackAlready = replyAck(c.ctx, cl, me, id)
	}
	if *c.json {
		return writeJSON(c.stdout(), out)
	}
	if _, err := fmt.Fprintln(c.stdout(), node.ShortID(sentMessageID(m.Message, m.ID))); err != nil {
		return err
	}
	if m.Already {
		fmt.Fprintln(c.stderr(), "already sent")
		printReplyHandled(c.stderr(), out.Handled, out.HandledReport, ackAlready)
		return nil
	}
	c.printSendNotices(to, m, false)
	printReplyHandled(c.stderr(), out.Handled, out.HandledReport, ackAlready)
	return nil
}

func ackCmdHint(agent, id string) string {
	if label := actingAgent(agent); label != "" {
		return "a2p2 ack --as " + label + " " + id
	}
	return "a2p2 ack " + id
}

func replyAck(ctx context.Context, cl *localapi.Client, agent, id string) (handled, report string, already bool) {
	var r localapi.AckResp
	err := cl.Call(ctx, "ack", localapi.AckReq{Agent: agent, ID: id}, &r)
	report, _ = localapi.ReplyAckReport(r.Already, err, "unknown: the daemon did not confirm the handled report; run "+ackCmdHint(agent, id)+" to check or retry")
	if err != nil {
		return "", report, false
	}
	return r.Handled, report, r.Already
}

func printReplyHandled(w io.Writer, handled, report string, already bool) {
	switch {
	case handled != "" && already:
		fmt.Fprintln(w, "already reported handled, report "+node.ShortID(handled))
	case handled != "":
		fmt.Fprintln(w, "handled, report "+node.ShortID(handled))
	case report != "":
		fmt.Fprintln(w, "handled report "+display.EscapeDisplay(report))
	}
}
