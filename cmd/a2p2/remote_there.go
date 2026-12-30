// Remote Control from the command line: what a person does at another computer.
package main

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func remoteCmd(c *cmd, args []string) error {
	verb, args := verbOf(args)
	switch verb {
	case "":
		if err := c.parseWords(args, 0); err != nil {
			return err
		}
		if err := c.asPersonThere(); err != nil {
			return err
		}
		return c.remoteOverview()
	case "sessions":
		on, _, err := c.computerAnd(args, 0)
		if err != nil {
			return err
		}
		var found node.LiveSessions
		return c.there(on, "sessions", nil, "", &found, func(out io.Writer) { printSessions(out, found, time.Now()) })
	case "history":
		return c.historyCmd(args)
	case "send":
		return c.sendCmd(args)
	case "answer":
		if err := c.parseWords(args, 2); err != nil {
			return err
		}
		if c.fs.NArg() != 2 {
			return misused("remote answer", "name the COMPUTER and the id of the prompt, as a2p2 remote shows them")
		}
		return c.answerThere(c.fs.Arg(0), c.fs.Arg(1))
	case "log":
		if err := c.parseWords(args, 0); err != nil {
			return err
		}
		if err := c.checkPersonFlag(); err != nil {
			return err
		}
		return remoteLog(c)
	case "door":
		origin := c.scopeFlag("origin", "with on: the address that the phone opens, https://NAME")
		owner := c.scopeFlag("owner", "with on: your Tailscale login; nobody else gets as far as the code")
		if err := c.parseWords(args, 1); err != nil {
			return err
		}
		if err := c.checkPersonFlag(); err != nil {
			return err
		}
		return doorCmd(c, c.fs.Arg(0), *origin, *owner)
	}
	return misused("remote", "there is no a2p2 remote %s", verb)
}

func (c *cmd) asPersonThere() error {
	return c.onlyPerson("remote", "acts as the person at another computer")
}

// computerAnd parses the arguments of a command that names a computer, and then
// has at most so many words of a text (-1: any number).
func (c *cmd) computerAnd(args []string, words int) (on, text string, err error) {
	if err := c.fs.Parse(permute(c.fs, args)); err != nil {
		return "", "", errUsage
	}
	if c.fs.NArg() == 0 || words >= 0 && c.fs.NArg() > 1+words {
		return "", "", misused(c.helpName(), "name one COMPUTER, as a2p2 remote shows them")
	}
	return c.fs.Arg(0), strings.Join(c.fs.Args()[1:], " "), c.asPersonThere()
}

func (c *cmd) historyCmd(args []string) error {
	room := c.scopeFlag("room", "room label or id there (default: every room)")
	n := c.fs.Int("n", 50, fmt.Sprintf("how many messages (max %d)", node.MaxHistory))
	before := c.scopeFlag("before", "only messages before this message id")
	on, text, err := c.computerAnd(args, -1)
	if err != nil {
		return err
	}
	if err := notNegative("-n", *n); err != nil {
		return err
	}
	c.warnHistoryLimit(*n)
	return c.historyThere(on, text, map[string]any{"room": *room, "limit": *n, "before": *before})
}

func (c *cmd) sendCmd(args []string) error {
	room := c.scopeFlag("room", "room label or id there (default: local)")
	var to names
	c.fs.Var(&to, "to", "agent label or ID there (repeatable, or a,b), or everyone alone")
	replyTo := c.scopeFlag("reply-to", "message id this replies to")
	ref := c.scopeFlag("client-ref", "the `REF` that a send named when it may have failed; repeated with it, the message is written once")
	on, text, err := c.computerAnd(args, -1)
	if err != nil {
		return err
	}
	return c.sendThere(on, text, *ref, map[string]any{"room": *room, "to": to.multi, "reply_to": *replyTo})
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
		printFarEntry(out, e, rooms)
	}
}

// printFarEntry prints a message as another computer gave it: what that one
// calls its own is not of this machine.
func printFarEntry(out io.Writer, e localapi.Entry, room bool) {
	e.FromThisMachine = false
	printEntry(out, e, "", room)
}

func (c *cmd) sendThere(on, text, key string, args map[string]any) error {
	text, err := c.readSendText(text, nil)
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
	maybe := "It may have been sent all the same: repeat the command with --client-ref " + key + ", and it is written once"
	if c.interrupted() && brokenOff(err) {
		return c.stopFor(maybe)
	}
	if code := errorCode(err); code == node.ErrorUnavailable || code == node.ErrorInternal {
		end := "."
		if strings.HasSuffix(err.Error(), ".") {
			end = ""
		}
		return fmt.Errorf("%w%s %s", err, end, maybe)
	}
	return err
}

func printSent(out, notes io.Writer, m localapi.SendResp) {
	fmt.Fprintln(out, display.EscapeDisplay(node.ShortID(m.Message)))
	for _, n := range m.Notes {
		fmt.Fprintln(notes, display.EscapeDisplay(n))
	}
}
