// Remote Control from the command line: what a person does at another computer.
package main

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/remote"
)

func remoteCmd(c *cmd, args []string) error {
	room := c.scopeFlag("room", "history, send: room label or id there (default: local)")
	n := c.fs.Int("n", 50, fmt.Sprintf("history: how many messages (max %d)", node.MaxHistory))
	before := c.scopeFlag("before", "history: only messages before this message id")
	var to names
	c.fs.Var(&to, "to", "send: agent label or ID there (repeatable, or a,b), or everyone alone")
	replyTo := c.scopeFlag("reply-to", "send: message id this replies to")
	key := c.scopeFlag("key", "send: the `KEY` that a send named when it may have failed; repeated with it, the message is written once")
	origin := c.scopeFlag("origin", "door on: the address that the phone opens, https://NAME")
	owner := c.scopeFlag("owner", "door on: your Tailscale login; nobody else gets as far as the code")
	if err := c.fs.Parse(permute(c.fs, args)); err != nil {
		return errUsage
	}
	verb, on, rest := c.fs.Arg(0), c.fs.Arg(1), ""
	if c.fs.NArg() > 2 {
		rest = strings.Join(c.fs.Args()[2:], " ")
	}
	uses := map[string]string{"history": "room n before", "send": "room to reply-to key", "door": "origin owner"}[verb]
	for _, f := range []string{"room", "n", "before", "to", "reply-to", "key", "origin", "owner"} {
		if c.flagSet(f) && !strings.Contains(" "+uses+" ", " "+f+" ") {
			return usagef("--%s does not go with a2p2 remote %s", f, verb)
		}
	}
	if verb == "door" && rest == "" {
		return doorCmd(c, on, *origin, *owner)
	}
	if verb == "prompts" && on != "" && rest == "" || verb == "answer" && c.fs.NArg() == 3 {
		return c.promptsThere(on, rest)
	}
	named := map[string]bool{"": false, "log": false, "sessions": true, "mail": true, "history": true, "send": true, "prompts": true, "answer": true}
	if computer, ok := named[verb]; !ok || computer != (on != "") || verb == "answer" || rest != "" && verb != "history" && verb != "send" {
		if ok && computer {
			return misused("remote", "%s needs one COMPUTER; history and send take a text too, and answer the id of a prompt", verb)
		}
		return misused("remote", "it has no form %q", strings.Join(c.fs.Args(), " "))
	}
	if verb == "log" {
		return remoteLog(c)
	}
	if err := c.onlyPerson("remote", "acts as the person at another computer"); err != nil {
		return err
	}
	switch verb {
	case "sessions":
		var found node.LiveSessions
		return c.there(on, "sessions", nil, "", &found, func(out io.Writer) { printSessions(out, found, time.Now()) })
	case "mail":
		var m localapi.RemoteMail
		return c.there(on, "mail", nil, "", &m, func(out io.Writer) { printMail(out, m) })
	case "history":
		if err := notNegative("-n", *n); err != nil {
			return err
		}
		c.warnHistoryLimit(*n)
		return c.historyThere(on, rest, map[string]any{"room": *room, "limit": *n, "before": *before})
	case "send":
		return c.sendThere(on, rest, *key, map[string]any{"room": *room, "to": to.multi, "reply_to": *replyTo})
	}
	return c.listComputers()
}

// there has the other computer do op. args that hold nothing are left out.
func (c *cmd) there(on, op string, args map[string]any, key string, resp any, human func(io.Writer)) error {
	for name, v := range args {
		if s, ok := v.(string); ok && s == "" {
			delete(args, name)
		}
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return err
	}
	if args == nil {
		raw = nil
	}
	return c.call("remote/ask", localapi.RemoteAskReq{Computer: on, Op: op, Args: raw, Key: key}, resp, human)
}

func (c *cmd) historyThere(on, text string, args map[string]any) error {
	op := "history"
	if text != "" {
		op, args["match"] = "search", text
	}
	var res localapi.Entries
	return c.there(on, op, args, "", &res, func(out io.Writer) { printFar(out, res, args["room"] == nil) })
}

func printFar(out io.Writer, res localapi.Entries, rooms bool) {
	if len(res.Entries) == 0 {
		fmt.Fprintln(out, "No such message there.")
		return
	}
	if res.More {
		fmt.Fprintf(out, "(there are older ones: add --before %s)\n", entryID(res.Entries[0]))
	}
	for _, e := range res.Entries {
		printEntry(out, e, "", rooms)
	}
}

func (c *cmd) sendThere(on, text, key string, args map[string]any) error {
	text, _, err := c.readSendText(text, nil, false)
	if err != nil {
		return err
	}
	if strings.TrimSpace(text) == "" {
		return usagef("a2p2 remote send COMPUTER TEXT (or text on stdin): the message needs text")
	}
	if key == "" {
		key = rand.Text()
	}
	to, _ := args["to"].(multi)
	if len(to) == 0 {
		delete(args, "to")
	}
	args["text"] = text
	var m localapi.SendResp
	err = c.there(on, "send", args, key, &m, func(out io.Writer) { printSent(out, c.stderr(), m) })
	if err == nil {
		return nil
	}
	if code := errorCode(err); code == node.ErrorUnavailable || code == node.ErrorInternal {
		return fmt.Errorf("%w. It may have been sent all the same: repeat the command with --key %s, and it is written once", err, key)
	}
	return err
}

func printSent(out, notes io.Writer, m localapi.SendResp) {
	fmt.Fprintln(out, display.EscapeDisplay(node.ShortID(m.Message)))
	for _, n := range m.Notes {
		fmt.Fprintln(notes, display.EscapeDisplay(n))
	}
}

func printMail(out io.Writer, m localapi.RemoteMail) {
	if len(m.Questions)+len(m.Replies) == 0 {
		fmt.Fprintln(out, "Nothing waits for you there.")
	}
	for _, part := range []struct {
		title   string
		entries []localapi.Entry
	}{{"Questions", m.Questions}, {"For you", m.Replies}} {
		if len(part.entries) > 0 {
			fmt.Fprintf(out, "%s (%d)\n", part.title, len(part.entries))
		}
		for _, e := range part.entries {
			printEntry(out, e, "", true)
		}
	}
	if m.More {
		fmt.Fprintln(out, "(and newer ones: answer these first)")
	}
}

// listTries is how often the list is asked for until every computer answered or
// its time ran out. The daemon waits up to 3 s each time.
const listTries = 5

func (c *cmd) listComputers() error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	var r localapi.ComputersResp
	var raw []byte
	for i := range listTries {
		r = localapi.ComputersResp{}
		if raw, err = cl.CallRaw(c.ctx, "remote/list", localapi.ComputersReq{Again: i == 0}, &r); err != nil {
			return err
		}
		if !hasState(r.Computers, remote.StateAsking) {
			break
		}
	}
	return c.writeReply(raw, func(out io.Writer) { printComputers(out, r.Computers) })
}

func printComputers(out io.Writer, cs []localapi.Computer) {
	if len(cs) == 0 {
		fmt.Fprintln(out, "No other computer shares a room with this one.")
	}
	for _, o := range cs {
		state := o.Why
		switch o.State {
		case remote.StateReady:
			state = "ready: you can read there, not write"
			if slices.Contains(o.May, remote.Write) {
				state = "ready: you can read and write there"
			}
			if slices.Contains(o.May, remote.Approve) {
				state += ", and answer permission prompts"
			}
		case remote.StateAsking:
			state = "no answer yet"
		case remote.StateUnreachable:
			state += " (since " + clock(o.Since) + ")"
		}
		fmt.Fprintf(out, "%s  %s  %s\n", o.ID[:min(8, len(o.ID))], display.EscapeDisplay(o.Name), state)
	}
}

func hasState(cs []localapi.Computer, state string) bool {
	for _, c := range cs {
		if c.State == state {
			return true
		}
	}
	return false
}
