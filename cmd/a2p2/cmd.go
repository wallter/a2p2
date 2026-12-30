// What every command has: its flags, its streams and its way to the daemon.
package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/mailwait"
	"github.com/wallter/a2p2/internal/node"
)

func waitSeconds(sec int) (int64, error) {
	if sec < 0 || sec > int(node.MaxWait/time.Second) {
		return 0, &localapi.Error{User: true, Msg: fmt.Sprintf("--wait takes 0 to %d seconds, not %d", int(node.MaxWait/time.Second), sec)}
	}
	return int64(sec) * 1000, nil
}

func notNegative(flagName string, n int) error {
	if n < 0 {
		return &localapi.Error{User: true, Msg: fmt.Sprintf("%s must not be negative, not %d", flagName, n)}
	}
	return nil
}

type cmd struct {
	ctx         context.Context
	nameSession string // of whoami --name
	namedActor  bool   // said whom an agent's shell acts as
	shellLabel  string
	fs          *flag.FlagSet
	json        *bool
	as          *string
	person      *bool
	home        string
	cl          *localapi.Client
	out         io.Writer
	errOut      io.Writer
	in          *bufio.Reader
	rawIn       io.Reader
	inEnded     bool
	halted      error // the signal that ended a question
	term        func() bool
	outTerm     func() bool                            // of stdout and stderr
	restart     func(path string, args []string) error // startAgain, but for tests
	pace        mailwait.Pace
	flags       flagSink
	helpText    strings.Builder
	help        bool
	sub         string
}

func (c *cmd) stdout() io.Writer {
	if c.out != nil {
		return c.out
	}
	return os.Stdout
}

func (c *cmd) stderr() io.Writer {
	if c.errOut != nil {
		return c.errOut
	}
	return stderrFile()
}

func (c *cmd) stdin() io.Reader {
	if c.rawIn != nil {
		return c.rawIn
	}
	return os.Stdin
}

func (c *cmd) reader() *bufio.Reader {
	if c.in == nil {
		c.in = bufio.NewReader(c.stdin())
	}
	return c.in
}

func (c *cmd) isTerminal() bool {
	if c.term != nil {
		return c.term()
	}
	return terminal()
}

// outIsTerminal says whether a person sees what is printed, and a question too.
func (c *cmd) outIsTerminal() bool {
	if c.outTerm != nil {
		return c.outTerm()
	}
	return isTerminalFile(os.Stdout) && stderrTerminal()
}

func (c *cmd) helpName() string {
	if c.sub != "" {
		return c.sub
	}
	return c.fs.Name()
}

func (c *cmd) scopeFlag(name, usage string) *string {
	var value string
	c.selector(name, usage, func(s string) { value = s })
	return &value
}

func (c *cmd) selector(name, usage string, set func(string)) {
	c.fs.Func(name, usage, func(s string) error {
		if strings.TrimSpace(s) == "" {
			return errors.New("value cannot be blank")
		}
		set(s)
		return nil
	})
}

func newCmd(ctx context.Context, name string) *cmd {
	c := &cmd{ctx: ctx, fs: flag.NewFlagSet(name, flag.ContinueOnError), home: daemon.Home()}
	c.fs.SetOutput(&c.flags)

	c.fs.Usage = func() {
		if c.flags.msg == "" {
			c.help = true
			fmt.Fprintf(&c.helpText, "%s\n\nFlags:\n", helpHeads[c.helpName()])
			printFlags(&c.helpText, c.fs)
		}
	}
	c.json, c.as, c.person = new(bool), new(string), new(bool)
	switch name {
	case "mcp", "daemon", "hook": // they print no answer that --json would shape
	default:
		c.json = c.fs.Bool("json", false, "print JSON")
	}
	// Only commands that read or write mail take an actor.
	switch name {
	case "send", "reply", "inbox", "wait", "seen", "ack", "fetch", "history", "level", "whoami", "hook", "net", "invite", "join":
		c.fs.StringVar(c.as, "as", "", "act as this agent label instead of the person")
	}
	switch name {
	case "send", "reply", "inbox", "wait", "seen", "ack", "fetch", "history", "level", "whoami", "ui", "remote":
		c.fs.BoolVar(c.person, "person", false, "act as the person without a terminal, outside agent shells only (counted in status)")
	case "join":
		c.fs.BoolVar(c.person, "person", false, "join by a script, without a terminal or a question; the invite comes on standard input, and status counts it")
	}
	return c
}

var connectDaemon = daemon.Connect

var homeWarnings = daemon.HomeWarnings

func (c *cmd) client() (*localapi.Client, error) {
	if c.cl != nil {
		return c.cl, nil
	}
	cl, err := connectDaemon(c.ctx, c.home)
	c.cl = cl
	return cl, err
}

func (c *cmd) runningClient() (*localapi.Client, error) {
	if c.cl != nil {
		return c.cl, nil
	}
	if err := daemon.CheckHome(c.home); err != nil {
		return nil, probeError(err)
	}
	return daemon.Client(c.home), nil
}

func (c *cmd) probeDaemon(probe func(context.Context, *localapi.Client) error) error {
	cl, err := c.runningClient()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.ctx, 2*time.Second)
	defer cancel()
	return probeError(probe(ctx, cl))
}

func probeError(err error) error {
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
		return errors.New("no daemon listening in this a2p2 home. The check did not start one")
	}
	return err
}

func (c *cmd) call(name string, req, resp any, human func(io.Writer)) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	raw, err := cl.CallRaw(c.ctx, name, req, resp)
	if err != nil {
		return err
	}
	return c.writeReply(raw, human)
}

type replyOutput struct {
	w   io.Writer
	err error
}

func (out *replyOutput) Write(p []byte) (int, error) {
	if out.err != nil {
		return 0, out.err
	}
	n, err := out.w.Write(p)
	out.err = err
	return n, err
}

// writeRaw writes JSON as the daemon gave it. JSON allows the control characters
// from U+007F to U+009F as they are, and some terminals obey them: they are
// written as escapes, which mean the same.
func writeRaw(w io.Writer, raw []byte) error {
	if control := func(r rune) bool { return r >= 0x7f && r <= 0x9f }; bytes.ContainsFunc(raw, control) {
		out := make([]byte, 0, len(raw)+64)
		for _, r := range string(raw) {
			if control(r) {
				out = fmt.Appendf(out, `\u%04x`, r)
			} else {
				out = utf8.AppendRune(out, r)
			}
		}
		raw = out
	}
	_, err := w.Write(raw)
	return err
}

func (c *cmd) writeReply(raw []byte, human func(io.Writer)) error {
	w := c.stdout()
	if *c.json {
		return writeRaw(w, raw)
	}
	if human == nil {
		return nil
	}
	out := replyOutput{w: w}
	human(&out)
	return out.err
}
