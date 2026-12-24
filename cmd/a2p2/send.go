package main

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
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
	text, explicitBlank, err := c.readSendText(rawText, choices, explicitBlank)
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
	var m localapi.SendResp
	return c.call("send", req, &m, func(out io.Writer) {
		c.printSent(out, req, m)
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

// stdinNoticeAfter is how long send and reply wait for the first byte of their
// text before saying where they are waiting. They keep reading: the other end
// of a pipe may be a long build.
var stdinNoticeAfter = 2 * time.Second

// noticeIfIdle reads r, and says on w that it is doing so if nothing arrives
// for stdinNoticeAfter.
func noticeIfIdle(r io.Reader, w io.Writer) io.Reader {
	done := make(chan struct{})
	timer := time.AfterFunc(stdinNoticeAfter, func() {
		defer close(done)
		fmt.Fprintln(w, "reading the text from standard input; give the text as an argument, or end the input, to send")
	})
	return &idleReader{r: r, stop: func() {
		// A notice already being written is finished before anything follows it.
		if !timer.Stop() {
			<-done
		}
	}}
}

type idleReader struct {
	r    io.Reader
	stop func()
}

func (i *idleReader) Read(p []byte) (int, error) {
	n, err := i.r.Read(p)
	if i.stop != nil && (n > 0 || err != nil) {
		i.stop()
		i.stop = nil
	}
	return n, err
}

func (c *cmd) readSendText(text string, choices []string, explicitBlank bool) (string, bool, error) {
	if text == "-" || (text == "" && !c.isTerminal()) {
		b, err := io.ReadAll(io.LimitReader(noticeIfIdle(c.stdin(), c.stderr()), core.MaxBodyBytes+1))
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
