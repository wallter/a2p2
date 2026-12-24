package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/mcpshim"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

var version = "dev"

func main() {
	if len(os.Args) < 2 {
		if _, err := fmt.Print(shortUsage); err != nil {
			fmt.Fprintln(os.Stderr, "a2p2:", errorText(err))
			os.Exit(1)
		}
		return
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	err := run(ctx, os.Args[1], os.Args[2:])
	var ce childExit
	if err != nil && !errors.Is(err, errWaitRanOut) && !errors.As(err, &ce) {
		fmt.Fprintln(stderrFile(), "a2p2:", errorText(err))
	}
	if os.Args[1] == "daemon" {
		switch {
		case errors.Is(err, store.ErrOldSchema):
			os.Exit(daemon.ExitOldSchema)
		case errors.Is(err, store.ErrNewSchema):
			os.Exit(daemon.ExitNewSchema)
		}
	}
	if code := exitStatus(err); code != 0 {
		os.Exit(code)
	}
}

var errUsage = errors.New("usage")

func errorText(err error) string { return display.EscapeDisplay(err.Error()) }

func usagef(format string, a ...any) error {
	return fmt.Errorf("%w: %s", errUsage, fmt.Sprintf(format, a...))
}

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
	registerFor time.Duration
	namedActor  bool // said whom an agent's shell acts as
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
	term        func() bool
	noSignals   bool
	pace        waitPace
	flags       flagSink
	helpText    strings.Builder
	help        bool
	sub         string
}

type flagSink struct{ msg string }

func (k *flagSink) Write(p []byte) (int, error) {
	if k.msg == "" {
		k.msg, _, _ = strings.Cut(strings.TrimSpace(string(p)), "\n")
	}
	return len(p), nil
}

type flagError string

func (e flagError) Error() string        { return string(e) }
func (e flagError) Is(target error) bool { return target == errUsage }

// removedFlags says, for a flag a command once had, what to run instead.
var removedFlags = map[string]string{
	"wait -notify":     "--notify was removed: a plain wait prints a line on mail; --notify-to PATH gives the fixed prompt to your program",
	"inbox -level":     "--level was removed: run a2p2 level --as LABEL (--room R | --all-rooms) addressed|all|none",
	"inbox -levels":    "--levels was removed: run a2p2 level --as LABEL [--room R]",
	"inbox -all-rooms": "--all-rooms was removed: every room is read without --room; to set levels run a2p2 level --as LABEL --all-rooms LEVEL",
	"wait -all-rooms":  "--all-rooms was removed: every room is waited for without --room; to set levels run a2p2 level --as LABEL --all-rooms LEVEL",
}

func flagLine(name, msg string) string {
	if f, ok := strings.CutPrefix(msg, "flag provided but not defined: "); ok {
		if instead := removedFlags[name+" "+f]; instead != "" {
			return instead
		}
		msg = "unknown flag " + f
	}
	return msg + "; a2p2 " + name + " -h lists its flags"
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
			if head := helpHead(c.helpName()); head != "" {
				fmt.Fprintf(&c.helpText, "%s\n\nFlags:\n", head)
			} else {
				fmt.Fprintf(&c.helpText, "Usage of %s:\n", name)
			}
			c.fs.SetOutput(&c.helpText)
			c.fs.PrintDefaults()
		}
	}
	c.json = c.fs.Bool("json", false, "print JSON")
	c.as = c.fs.String("as", "", "act as this agent label instead of the person")
	personHelp := "act as the person without a terminal or in an agent's shell; status counts it"
	switch name {
	case "net":
		personHelp = "no effect here. net on and net off require a terminal. net check needs none."
	case "join", "confirm", "room":
		personHelp = "no effect here. Decisions still require a terminal."
	}
	c.person = c.fs.Bool("person", false, personHelp)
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

func (c *cmd) writeReply(raw []byte, human func(io.Writer)) error {
	w := c.stdout()
	if *c.json {
		_, err := w.Write(raw)
		return err
	}
	if human == nil {
		return nil
	}
	out := replyOutput{w: w}
	human(&out)
	return out.err
}

func run(ctx context.Context, name string, args []string) (err error) {
	c := newCmd(ctx, name)
	defer func() {
		if c.help && errors.Is(err, errUsage) {
			fmt.Fprint(c.stderr(), c.helpText.String())
			err = nil
		}
		if errors.Is(err, errUsage) && c.flags.msg != "" {
			err = flagError(flagLine(c.helpName(), c.flags.msg))
		}
		var apiErr *localapi.Error
		if !*c.json && errors.As(err, &apiErr) && apiErr.User {
			err = cliError(apiErr)
		}
	}()
	switch name {
	case "help", "-h", "--help":
		_, err := fmt.Fprint(c.stdout(), helpFor(args))
		return err
	case "version", "--version":
		return versionCmd(c, args, c.stdout())

	case "daemon":
		wait := c.fs.Bool("wait", false, "if a daemon runs already, wait for it to end and take over (for a service)")
		if err := c.fs.Parse(args); err != nil {
			return errUsage
		}
		if c.fs.NArg() > 0 {
			return usagef("a2p2 daemon [--wait]: takes no arguments")
		}
		slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
		return daemon.RunWith(ctx, c.home, version, daemon.RunOpts{WaitLock: *wait})

	case "stop":
		if err := c.fs.Parse(permute(c.fs, args)); err != nil || c.fs.NArg() > 0 {
			return usagef("a2p2 stop: takes no arguments")
		}
		cl, ok := daemon.Running(ctx, c.home)
		if !ok {

			if _, err := os.Stat(c.home); err != nil || daemon.WaitStopped(c.home, 0) {
				_, err := fmt.Fprintln(c.stdout(), "not running")
				return err
			}
		}
		if err := stopDaemon(c, cl); err != nil {
			return err
		}
		fmt.Fprintln(c.stderr(), "stopped; the next a2p2 command on this machine starts it again")
		return nil

	case "mcp":
		h := c.fs.String("harness", "mcp", "harness launching this server")
		label := c.fs.String("name", os.Getenv("A2P2_NAME"), "agent label (default: <harness>-<directory>)")
		lead := c.fs.String("lead", "", "serve a worker of this agent on this machine: it can only send to it and read its inbox")
		if err := c.fs.Parse(args); err != nil {
			return errUsage
		}
		if c.fs.NArg() > 0 {
			return usagef("a2p2 mcp --harness NAME [--name LABEL] [--lead AGENT]: takes no other arguments")
		}

		given := false
		c.fs.Visit(func(f *flag.Flag) { given = given || f.Name == "lead" })
		if given && *lead == "" {
			return usagef("--lead is empty; name the agent this worker is for")
		}

		slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
		var ready localapi.BriefStatus
		cl, err := daemon.ConnectWithStatus(ctx, c.home, &ready)
		if localapi.IsVersion(err) {

			cl, err = daemon.Client(c.home), nil
		}
		if err != nil {
			return err
		}
		cwd := os.Getenv("CLAUDE_PROJECT_DIR")
		if cwd == "" {
			cwd, _ = os.Getwd()
		}
		wakes := func() bool {
			cfg, err := daemon.LoadConfig(c.home)
			return err == nil && *h == "claude" && harness.Wakes(cfg.Wake, "") && harness.WakeInstalled(harness.Options{})
		}
		return mcpshim.Run(ctx, cl, ready, *h, *label, cwd, *lead, version, wakes, newDaemonStarter(ctx, cl, c.home).ensure)

	case "hook":
		h := c.fs.String("harness", "", "harness running this hook")
		ev := c.fs.String("event", "", "hook event name")
		if err := c.fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return errUsage
			}
			fmt.Fprintln(c.stderr(), "a2p2 hook:", c.flags.msg)
			return nil
		}
		if c.fs.NArg() > 0 {

			fmt.Fprintln(c.stderr(), "a2p2 hook: a2p2 hook --harness NAME --event EVENT takes no other arguments")
			return nil
		}

		out, end := harness.HookOutput(*h, c.stdout())
		defer end()
		if daemon.CheckHome(c.home) != nil {
			return nil
		}
		if _, err := os.Lstat(daemon.SockPath(c.home)); err != nil && *ev != harness.WakeEvent {
			return nil
		}
		cfg, err := daemon.LoadConfig(c.home)
		if err != nil {
			cfg.Wake = daemon.WakeOff
		}
		cl := daemon.Client(c.home)
		if *ev == harness.WakeEvent {
			return c.hookWake(cl, c.hookAgent(cl, *h, cfg.Wake))
		}
		hctx, cancel := context.WithTimeout(ctx, hookCallFor)
		defer cancel()
		_ = harness.HookWith(hctx, cl, *h, *ev, *c.as, cfg.Wake, c.stdin(), out)
		return nil

	case "install", "uninstall":
		fn := harness.Install
		if name == "uninstall" {
			fn = harness.Uninstall
		}
		return runInstall(c, name, args, fn)

	case "doctor":
		return doctor(c, args)
	case "send":
		return send(c, args)
	case "reply":
		return replyCmd(c, args)
	case "fetch":
		return fetch(c, args)
	case "inbox":
		return inbox(c, args)
	case "wait":
		return waitCmd(c, args)
	case "history":
		return history(c, args)
	case "net":
		return netCmd(c, args)
	case "join":
		return join(c, args)
	case "room":
		return room(c, args)
	case "invite":
		return invite(c, args)
	case "confirm":
		return confirm(c, args)
	case "alerts":
		return alerts(c, args)
	case "ack":
		return ack(c, args)
	case "seen":
		return seenCmd(c, args)
	case "level":
		return levelCmd(c, args)
	case "ui":
		return uiCmd(c, args)
	case "allow":
		return allowCmd(c, args)
	case "secret":
		return secretCmd(c, args)
	}

	switch name {
	case "status":
		return statusCmd(c, args)
	case "trace":
		return traceCmd(c, args)
	}
	return unknownCommand(name)
}

const badAgentIDSuffix = " is not an agent id (label@machine, as peers and a2p2 status list them; or human, or everyone)"

func cliError(err *localapi.Error) error {
	switch {
	case strings.HasPrefix(err.Msg, "no room ") && strings.HasSuffix(err.Msg, " here"):
		return fmt.Errorf("%w. Run a2p2 room list to see rooms on this machine", err)
	case strings.HasSuffix(err.Msg, badAgentIDSuffix):
		id := strings.TrimSuffix(err.Msg, badAgentIDSuffix)
		return &localapi.Error{User: true, Msg: id + " needs a full agent ID, such as human@1a2b3c4d. Run a2p2 room list ROOM for machine IDs"}
	case strings.HasPrefix(err.Msg, "not an invite:"), strings.HasPrefix(err.Msg, "bad invite token:"):
		return &localapi.Error{User: true, Msg: "that invite is not valid: it may be cut short or mistyped. " +
			"Paste the whole invite, starting with a2p2:, or ask for a new one"}
	case strings.HasPrefix(err.Msg, "no member ") && strings.HasSuffix(err.Msg, " in the room"):
		return fmt.Errorf("%w. Run a2p2 room list ROOM to see its machines", err)
	case err.Msg == "no such request":
		return &localapi.Error{User: true, Msg: "no request with that ID is waiting. Run a2p2 confirm to list them"}
	case err.Msg == members.ReasonAlreadyAdmin:
		return &localapi.Error{User: true, Msg: "this machine already lists that member as an admin. Run a2p2 room list ROOM to see the members"}
	case err.Msg == node.ErrNotHeld.Error():
		return &localapi.Error{User: true, Msg: "this machine has no message with that ID. Run a2p2 history --room ROOM to find a message ID"}
	}
	return err
}

// permute moves the flags before the other arguments, so that they may stand
// anywhere. What follows -- stays as it is.
func permute(fs *flag.FlagSet, args []string) []string {
	args, _ = reorder(fs, args, nil)
	return args
}

// reorder is permute, with isText for a command whose last arguments are a
// text: it says of an argument that is no flag of the command whether it is
// part of the text. One that is not is returned as unknown.
func reorder(fs *flag.FlagSet, args []string, isText func(arg string, first bool) bool) (ordered []string, unknown string) {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if len(a) < 2 || a[0] != '-' {
			pos = append(pos, a)
			continue
		}
		name, _, _ := strings.Cut(strings.TrimLeft(a, "-"), "=")
		f := fs.Lookup(name)
		if f == nil && isText != nil && name != "h" && name != "help" {
			if !isText(a, len(pos) == 0) {
				return nil, a
			}
			pos = append(pos, a)
			continue
		}
		flags = append(flags, a)
		if strings.Contains(a, "=") {
			continue
		}
		if f == nil {
			continue
		}
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
			continue
		}
		if i+1 == len(args) {

			return flags, ""
		}
		i++
		flags = append(flags, args[i])
	}
	return append(append(flags, "--"), pos...), ""
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

// names is a repeatable flag that also takes several names with commas between.
type names struct{ multi }

func (n *names) Set(v string) error {
	for part := range strings.SplitSeq(v, ",") {
		n.multi = append(n.multi, strings.TrimSpace(part))
	}
	return nil
}
