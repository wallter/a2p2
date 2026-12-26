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
	replaces := c.scopeFlag("replaces", `edit your message. To withdraw, pass an explicit empty argument ""`)
	var clientRef string
	c.fs.Func("client-ref", "reuse this `KEY` to retry the same text send within 30 days (1 to 128 printable ASCII bytes, no files)", func(key string) error {
		if key == "" || clientRef != "" {
			return errors.New("give one nonempty key per send")
		}
		clientRef = key
		return nil
	})
	var to names
	var files, choices multi
	c.fs.Var(&to, "to", "agent label or ID (repeatable, or a,b), or everyone alone. Start room posts with @everyone to reach agents at level addressed")
	c.fs.Var(&choices, "choice", "an answer the reader may pick, which makes the message a question (repeatable, at most 8)")
	c.fs.Var(&files, "file", "attach this file (repeatable, at most 8); with --replaces, sha384:HEX keeps a file")
	if err := c.parseWithText(args); err != nil {
		return err
	}

	everyone := slices.Contains(to.multi, node.Everyone)
	switch {
	case clientRef != "" && len(files) != 0:
		return flagError("--client-ref cannot be combined with --file")
	case *replaces != "" && (*replyTo != "" || len(choices) > 0):
		return flagError("--replaces takes new text and files, and the same --to or none; leave out --reply-to and --choice")
	case len(files) > 0 && len(choices) > 0:
		return flagError("--file cannot be combined with --choice")
	case everyone && len(to.multi) != 1:
		return flagError("--to everyone must be the only --to")
	}
	if err := resolveSendFiles(files, true); err != nil {
		return err
	}
	rawText := strings.Join(c.fs.Args(), " ")
	// An empty argument withdraws, and standard input has no say in it.
	withdraw := *replaces != "" && c.fs.NArg() == 1 && strings.TrimSpace(rawText) == ""
	var text string
	if !withdraw {
		var err error
		if text, err = c.readSendText(rawText, choices); err != nil {
			return err
		}
	}
	if strings.TrimSpace(text) == "" {
		if len(files) > 0 {
			return usagef("a file goes with a message's text: a2p2 send --file PATH \"what it is\"")
		}
		if *replaces == "" {
			return usagef("a2p2 send [flags] TEXT (or text on stdin): the message needs text; --to AGENT names who it is for, and a2p2 reply ID TEXT answers a message")
		}
		if !withdraw {
			return flagError(`no replacement text. To withdraw: a2p2 send --replaces ID ""`)
		}
	}
	if *roomName == "" && *replyTo == "" && *replaces == "" {
		if err := c.checkRoomWord(c.fs.Args()); err != nil {
			return err
		}
	}
	me, err := c.who("send", true)
	if err != nil {
		return err
	}
	req := localapi.SendReq{Agent: me, Room: *roomName, Text: text, To: to.multi, Names: true, ReplyTo: *replyTo,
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

// readSendText is the text of the arguments, or of standard input.
func (c *cmd) readSendText(text string, choices []string) (string, error) {
	if text == "-" || (text == "" && !c.isTerminal()) {
		in := noticeIfIdle(c.stdin(), c.stderr())
		b, err := interruptible(c, "nothing was sent", func() ([]byte, error) { return io.ReadAll(io.LimitReader(in, core.MaxBodyBytes+1)) })
		if err != nil {
			return "", err
		}
		if len(b) > core.MaxBodyBytes {
			return "", &tooLongError{size: len(b), atLeast: true}
		}
		text = strings.TrimRight(string(b), "\n")
	}
	if !utf8.ValidString(text) || slices.ContainsFunc(choices, func(s string) bool { return !utf8.ValidString(s) }) {
		if len(choices) > 0 {
			return "", flagError("message text and choices must be valid UTF-8")
		}
		return "", flagError("message text must be valid UTF-8")
	}
	if size := core.EncodedBodySize(text, choices); size > core.MaxBodyBytes {
		return "", &tooLongError{size: size, text: len(text)}
	}
	return text, nil
}
