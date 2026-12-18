package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/wallter/a2p2/internal/core"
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
	var to, files multi
	c.fs.Var(&to, "to", "override thread recipients (repeatable), or everyone alone")
	c.fs.Var(&files, "file", "attach this file (repeatable, at most 8)")
	if err := c.fs.Parse(knownFlagsFirst(c.fs, args)); err != nil {
		return errUsage
	}

	everyone := slices.Contains(to, node.Everyone)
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
	for i, p := range files {
		abs, err := filepath.Abs(p)
		if err != nil {
			return err
		}
		files[i] = abs
	}

	text := strings.Join(c.fs.Args()[1:], " ")
	if text == "-" || (text == "" && !terminal()) {
		b, err := io.ReadAll(io.LimitReader(os.Stdin, core.MaxBodyBytes+1))
		if err != nil {
			return err
		}
		if len(b) > core.MaxBodyBytes {
			return usagef("input exceeds %d bytes. Shorten it, split it into several messages, or send it with --file PATH", core.MaxBodyBytes)
		}
		text = strings.TrimRight(string(b), "\n")
	}
	if !utf8.ValidString(text) {
		return flagError("message text must be valid UTF-8")
	}
	if strings.TrimSpace(text) == "" {
		if len(files) > 0 {
			return usagef("a file goes with a reply's text: a2p2 reply --file PATH ID \"what it is\"")
		}
		return usagef("a2p2 reply [flags] ID TEXT (or text on stdin): the reply needs text")
	}

	me, err := c.who("reply", true)
	if err != nil {
		return err
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	req := localapi.SendReq{Agent: me, Text: text, To: to, ReplyTo: id, Thread: true, Files: files, ClientRef: clientRef}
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
			return writeJSON(os.Stdout, out)
		}
		var sout replyOutput
		printSendFiles(&sout, w)
		if sout.err != nil {
			return sout.err
		}
		if bareName(to) {
			fmt.Fprintln(os.Stderr, "to "+escapeAll(w.To, ", "))
		}
		if w.State == node.RequestSent {
			if line := notRegisteredLine(w.NotRegistered); line != "" {
				fmt.Fprintln(os.Stderr, line)
			}
			if len(w.Quiet) > 0 {
				fmt.Fprintln(os.Stderr, localapi.QuietText(w.Quiet))
			}
		}
		printReplyHandled(os.Stderr, out.Handled, out.HandledReport, ackAlready)
		return nil
	}

	var m localapi.SendResp
	if err := cl.Call(c.ctx, "send", req, &m); err != nil {
		return err
	}
	out := replyResp{SendResp: m}
	var ackAlready bool
	if m.Already {
		out.HandledReport = "not sent: original reply was already sent; run " + ackCmdHint(me, id) + " if the original still needs a handled report"
	} else {
		out.Handled, out.HandledReport, ackAlready = replyAck(c.ctx, cl, me, id)
	}
	if *c.json {
		return writeJSON(os.Stdout, out)
	}
	sentID := m.Message
	if sentID == "" {
		sentID = m.ID
	}
	if _, err := fmt.Fprintln(os.Stdout, node.ShortID(sentID)); err != nil {
		return err
	}
	if m.Already {
		fmt.Fprintln(os.Stderr, "already sent")
		printReplyHandled(os.Stderr, out.Handled, out.HandledReport, ackAlready)
		return nil
	}
	if bareName(to) {
		fmt.Fprintln(os.Stderr, "to "+escapeAll(m.To, ", "))
	}
	if m.ToOmitted > 0 {
		fmt.Fprintf(os.Stderr, "addressed to at most %d agents: %d who posted in the thread were left out\n", len(m.To), m.ToOmitted)
	}
	if line := notRegisteredLine(m.NotRegistered); line != "" {
		fmt.Fprintln(os.Stderr, line)
	}
	if len(m.Quiet) > 0 {
		fmt.Fprintln(os.Stderr, localapi.QuietText(m.Quiet))
	}
	printReplyHandled(os.Stderr, out.Handled, out.HandledReport, ackAlready)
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
	var ue *localapi.Error
	switch {
	case err == nil && r.Already:
		return r.Handled, "sent before: the original was already marked handled", true
	case err == nil:
		return r.Handled, "sent: the original is marked handled", false
	case errors.As(err, &ue) && ue.User && ue.Code == node.ErrorNotAllowed && ue.Msg == node.ErrAckNotAddressed.Error():
		return "", "not sent: room post did not ask for handled reports", false
	case errors.As(err, &ue) && ue.User:
		return "", "not sent: " + ue.Msg, false
	default:
		return "", "unknown: the daemon did not confirm the handled report; run " + ackCmdHint(agent, id) + " to check or retry", false
	}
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
