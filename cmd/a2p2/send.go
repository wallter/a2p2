package main

import (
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
	"github.com/wallter/a2p2/internal/store"
)

func send(c *cmd, args []string) error {
	roomName := c.scopeFlag("room", "room label or id (default: local)")
	replyTo := c.scopeFlag("reply-to", "message id this replies to")
	allowSecret := c.fs.Bool("allow-secret", false, "send text the secret check refused (a false positive only)")
	askHandled := c.fs.Bool("ask-handled", false, "request handling reports for a room-wide post only")
	replaces := c.scopeFlag("replaces", `edit your message. To withdraw, pass an explicit empty argument ""`)
	var clientRef string
	c.fs.Func("client-ref", "reuse this `KEY` to retry the same text send within 30 days (1 to 128 printable ASCII bytes, no files)", func(key string) error {
		if key == "" || clientRef != "" {
			return errors.New("give one nonempty key per send")
		}
		clientRef = key
		return nil
	})
	var to, files, choices multi
	c.fs.Var(&to, "to", "agent label or ID (repeatable), or everyone alone. Start room posts with @everyone to reach agents at level addressed")
	c.fs.Var(&choices, "choice", "an answer the reader may pick, which makes the message a question (repeatable, at most 8)")
	c.fs.Var(&files, "file", "attach this file (repeatable, at most 8); with --replaces, sha384:HEX keeps a file")
	if err := c.fs.Parse(knownFlagsFirst(c.fs, args)); err != nil {
		return errUsage
	}

	everyone := slices.Contains(to, node.Everyone)
	switch {
	case clientRef != "" && len(files) != 0:
		return flagError("--client-ref cannot be combined with --file")
	case *replaces != "" && (len(to) > 0 || *replyTo != "" || *askHandled || len(choices) > 0):
		return flagError("--replaces keeps the original recipients, parent and choices. Use a new message to change them")
	case len(files) > 0 && len(choices) > 0:
		return flagError("--file cannot be combined with --choice")
	case everyone && len(to) != 1:
		return flagError("--to everyone must be the only --to")
	case *askHandled && !everyone && (len(to) > 0 || *replyTo != ""):
		return flagError("for an addressed message, omit --ask-handled. Recipients can already report completion with a2p2 ack ID")
	}
	if err := resolveSendFiles(files, true); err != nil {
		return err
	}
	rawText := strings.Join(c.fs.Args(), " ")
	explicitBlank := c.fs.NArg() == 1 && strings.TrimSpace(rawText) == ""
	text, explicitBlank, err := readSendText(rawText, choices, explicitBlank)
	if err != nil {
		return err
	}
	if strings.TrimSpace(text) == "" {
		if len(files) > 0 {
			return usagef("a file goes with a message's text: a2p2 send --file PATH \"what it is\"")
		}
		if *replaces == "" {
			return usagef("a2p2 send [flags] TEXT (or text on stdin): the message needs text; --to AGENT names who it is for and --reply-to ID answers a message")
		}
		if !explicitBlank {
			return flagError(`no replacement text. To withdraw, use a2p2 send --replaces ID "" without piped input`)
		}
	}
	me, err := c.who("send", true)
	if err != nil {
		return err
	}
	req := localapi.SendReq{Agent: me, Room: *roomName, Text: text, To: to, ReplyTo: *replyTo, AskHandled: *askHandled,
		Replaces: *replaces, Files: files, Choices: choices, ClientRef: clientRef, AllowSecret: *allowSecret}
	autoRoom := *roomName == "" && *replaces == "" && *replyTo == ""
	if len(files) > 0 {
		var w localapi.SendFilesResp
		return c.call("send", req, &w, func(out io.Writer) {
			printSendFiles(out, w)
			if w.State == node.RequestSent {
				amended(*replaces, text)
			}
			printSendFilesNotices(to, w, autoRoom)
		})
	}
	var m localapi.SendResp
	return c.call("send", req, &m, func(out io.Writer) {
		id := sentMessageID(m.Message, m.ID)
		fmt.Fprintln(out, node.ShortID(id))
		if m.Already {
			fmt.Fprintln(os.Stderr, "already sent")
			return
		}
		amended(*replaces, text)
		if len(choices) > 0 && toThePerson(to) {
			fmt.Fprintln(os.Stderr, "the person answers in a2p2 ui, or in their own terminal (not an agent's shell): a2p2 send --reply-to "+node.ShortID(id)+" <choice>")
		}
		printSendNotices(to, m, autoRoom)
	})
}

func resolveSendFiles(files []string, allowKept bool) error {
	for i, p := range files {
		if allowKept && strings.HasPrefix(p, node.KeptPrefix) {
			continue
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return err
		}
		files[i] = abs
	}
	return nil
}

func readSendText(text string, choices []string, explicitBlank bool) (string, bool, error) {
	if text == "-" || (text == "" && !terminal()) {
		b, err := io.ReadAll(io.LimitReader(os.Stdin, core.MaxBodyBytes+1))
		if err != nil {
			return "", false, err
		}
		if len(b) > core.MaxBodyBytes {
			return "", false, &tooLongError{size: len(b), atLeast: true}
		}
		explicitBlank = explicitBlank && len(b) == 0
		text = strings.TrimRight(string(b), "\n")
	}
	if !utf8.ValidString(text) || slices.ContainsFunc(choices, func(s string) bool { return !utf8.ValidString(s) }) {
		if len(choices) > 0 {
			return "", false, flagError("message text and choices must be valid UTF-8")
		}
		return "", false, flagError("message text must be valid UTF-8")
	}
	if size := core.EncodedBodySize(text, choices); size > core.MaxBodyBytes {
		return "", false, &tooLongError{size: size, text: len(text)}
	}
	return text, explicitBlank, nil
}

func sentMessageID(msg, id string) string {
	if msg != "" {
		return msg
	}
	return id
}

func printSendFilesNotices(to []string, w localapi.SendFilesResp, autoRoom bool) {
	if autoRoom && w.RoomLabel != "" && w.RoomLabel != node.LocalLabel {
		fmt.Fprintln(os.Stderr, "in room "+display.EscapeDisplay(w.RoomLabel))
	}
	if bareName(to) {
		fmt.Fprintln(os.Stderr, "to "+escapeAll(w.To, ", "))
	}
	if w.State == node.RequestSent {
		if line := notRegisteredLine(w.NotRegistered); line != "" {
			fmt.Fprintln(os.Stderr, "warning: "+line)
		}
		if len(w.Quiet) > 0 {
			fmt.Fprintln(os.Stderr, localapi.QuietText(w.Quiet))
		}
	}
}

func printSendNotices(to []string, m localapi.SendResp, autoRoom bool) {
	if autoRoom && m.RoomLabel != "" && m.RoomLabel != node.LocalLabel {
		fmt.Fprintln(os.Stderr, "in room "+display.EscapeDisplay(m.RoomLabel))
	}
	if bareName(to) {
		fmt.Fprintln(os.Stderr, "to "+escapeAll(m.To, ", "))
	}
	if m.ToOmitted > 0 {
		fmt.Fprintf(os.Stderr, "addressed to at most %d agents: %d who posted in the thread were left out\n", len(m.To), m.ToOmitted)
	}
	if line := notRegisteredLine(m.NotRegistered); line != "" {
		fmt.Fprintln(os.Stderr, "warning: "+line)
	}
	if len(m.NotSeen) > 0 {
		fmt.Fprintln(os.Stderr, localapi.NotSeenText(m.NotSeen))
	}
	if len(m.Quiet) > 0 {
		fmt.Fprintln(os.Stderr, localapi.QuietText(m.Quiet))
	}
}

func bareName(to []string) bool {
	return slices.ContainsFunc(to, func(v string) bool {
		return !strings.Contains(v, "@") && v != node.HumanLabel && v != node.Everyone
	})
}

func notRegisteredLine(ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	who := strings.Join(ids[:min(len(ids), 3)], ", ")
	if len(ids) > 3 {
		who += fmt.Sprintf(" and %d more", len(ids)-3)
	}
	if len(ids) == 1 {
		return "held for " + who + " until it first uses a2p2 on this machine (its whoami tool, or a2p2 inbox --as LABEL), then unread for it" + heldWindow
	}
	return "held for " + who + " until each first uses a2p2 on this machine (its whoami tool, or a2p2 inbox --as LABEL), then unread for each" + heldWindow
}

var heldWindow = fmt.Sprintf(" (while among this machine's newest %d messages)", store.RegisterWindow)

func printSendFiles(w io.Writer, r localapi.SendFilesResp) {
	if r.State == node.RequestSent {
		fmt.Fprintln(w, node.ShortID(r.Message))
		return
	}
	if r.State == node.RequestDeclined {
		fmt.Fprintf(w, "request %s declined: nothing was sent\n", r.Request)
		return
	}
	fmt.Fprintf(w, "request %s %s: a person must confirm on this machine; nothing is sent until then\n", r.Request, r.State)
	fmt.Fprintf(w, "Review it with: a2p2 confirm %s\n", r.Request)
}

func toThePerson(to []string) bool {
	if len(to) == 0 {
		return true
	}
	return slices.ContainsFunc(to, func(v string) bool {
		l, _, _ := strings.Cut(v, "@")
		return v == node.Everyone || node.IsPerson(l)
	})
}

func amended(replaces, text string) {
	switch {
	case replaces == "":
	case strings.TrimSpace(text) == "":
		fmt.Fprintln(os.Stderr, "withdrew "+display.EscapeDisplay(replaces))
	default:
		fmt.Fprintln(os.Stderr, "replaced the text of "+display.EscapeDisplay(replaces))
	}
}
