// Command a2p2 is the whole product: daemon, CLI, MCP shim and harness hook
// in one binary. See docs/DESIGN.md. The commands are wiring over the local
// API (PROTOCOL section 7); --json prints a response unchanged. This file
// holds main, run's switch over the commands, and the flag and error
// machinery they share; each command is in the file named for it.
package main

import (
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
	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/mcpshim"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

var version = "dev" // set by -ldflags at release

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
	if err != nil && !errors.Is(err, errWaitRanOut) {
		fmt.Fprintln(os.Stderr, "a2p2:", errorText(err))
	}
	if os.Args[1] == "daemon" {
		switch {
		case errors.Is(err, store.ErrOldSchema):
			os.Exit(daemon.ExitOldSchema)
		case errors.Is(err, store.ErrNewSchema):
			os.Exit(daemon.ExitNewSchema)
		}
	}
	if code := exitCode(err); code != 0 {
		os.Exit(code)
	}
}

var errUsage = errors.New("usage")

// errorText is an error as the last line of a command: escaped as one
// line, since an error can quote what another machine sent (a refusal, an
// address, a name) and no error of a2p2 spans lines.
func errorText(err error) string { return node.EscapeDisplay(err.Error()) }

func usagef(format string, a ...any) error {
	return fmt.Errorf("%w: %s", errUsage, fmt.Sprintf(format, a...))
}

// waitSeconds checks a --wait given in seconds against what the daemon
// allows, and says so in the flag's terms, not in the local API's field.
func waitSeconds(sec int) (int64, error) {
	if sec < 0 || sec > int(node.MaxWait/time.Second) {
		return 0, &localapi.Error{User: true, Msg: fmt.Sprintf("--wait takes 0 to %d seconds, not %d", int(node.MaxWait/time.Second), sec)}
	}
	return int64(sec) * 1000, nil
}

// notNegative checks a count flag, so that the error names the flag typed.
func notNegative(flagName string, n int) error {
	if n < 0 {
		return &localapi.Error{User: true, Msg: fmt.Sprintf("%s must not be negative, not %d", flagName, n)}
	}
	return nil
}

// cmd bundles what most subcommands need.
type cmd struct {
	ctx         context.Context
	registerFor time.Duration // when set, one register call is limited to it (a2p2 wait)
	fs          *flag.FlagSet
	json        *bool
	as          *string
	person      *bool
	home        string
	cl          *localapi.Client
	flags       flagSink
	helpText    strings.Builder
	help        bool   // -h was asked for: the flags are printed and that is the answer
	sub         string // the subcommand whose flags were being read, for its -h line
}

// flagSink keeps what the flag package says about a bad flag, so that the
// command can answer in one line instead of Go's dump of every flag.
type flagSink struct{ msg string }

func (k *flagSink) Write(p []byte) (int, error) {
	if k.msg == "" {
		k.msg, _, _ = strings.Cut(strings.TrimSpace(string(p)), "\n")
	}
	return len(p), nil
}

// flagError is a usage error that is its own one line.
type flagError string

func (e flagError) Error() string        { return string(e) }
func (e flagError) Is(target error) bool { return target == errUsage }

// flagLine is the one line for a flag error: the unknown flag or the bad
// value, then where the flags are listed.
func flagLine(name, msg string) string {
	if f, ok := strings.CutPrefix(msg, "flag provided but not defined: "); ok {
		msg = "unknown flag " + f
	}
	return msg + "; a2p2 " + name + " -h lists its flags"
}

// helpName keeps the -h heading and the hint after a flag error in sync.
// A subcommand such as "net check" shares its parent's FlagSet, so the
// FlagSet name alone would point the reader to "net -h".
func (c *cmd) helpName() string {
	if c.sub != "" {
		return c.sub
	}
	return c.fs.Name()
}

// scopeFlag distinguishes an omitted selector from an empty shell variable.
// Falling back to the default can read every room or turn a reply into a post.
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
	// flag calls Usage for both -h and parse errors. On error it first
	// writes a diagnostic to c.flags, which run turns into a one-line hint.
	c.fs.Usage = func() {
		if c.flags.msg == "" {
			c.help = true
			if head := helpHead(c.helpName()); head != "" {
				fmt.Fprintf(&c.helpText, "%s\n\nFlags:\n", head)
			} else {
				fmt.Fprintf(&c.helpText, "Usage of %s:\n", name)
			}
			c.fs.SetOutput(&c.helpText) // printed when the command is known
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

// connectDaemon is daemon.Connect; tests replace it so that no test starts a
// daemon.
var connectDaemon = daemon.Connect

// homeWarnings is daemon.HomeWarnings, printed by status and doctor; tests
// replace it.
var homeWarnings = daemon.HomeWarnings

func (c *cmd) client() (*localapi.Client, error) {
	if c.cl != nil {
		return c.cl, nil
	}
	cl, err := connectDaemon(c.ctx, c.home)
	c.cl = cl
	return cl, err
}

// runningClient selects the existing socket without creating a home,
// starting a daemon or making a preliminary status request.
func (c *cmd) runningClient() (*localapi.Client, error) {
	if c.cl != nil {
		return c.cl, nil
	}
	if err := daemon.CheckHome(c.home); err != nil {
		return nil, probeError(err)
	}
	return daemon.Client(c.home), nil
}

// Only lightweight probes share the two-second deadline. Counting mail
// across rooms can take longer.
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

// call makes one local API call; with --json it prints the response as
// received. Otherwise human, if provided, writes to the supplied writer.
// Both paths return stdout errors.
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

// Keep stdout in order with stderr diagnostics (notably send IDs and
// invite tokens). Formatters can write several lines. A failed write
// stops further output and reaches the command's exit status.
type replyOutput struct {
	err error
}

func (out *replyOutput) Write(p []byte) (int, error) {
	if out.err != nil {
		return 0, out.err
	}
	n, err := os.Stdout.Write(p)
	out.err = err
	return n, err
}

func (c *cmd) writeReply(raw []byte, human func(io.Writer)) error {
	if *c.json {
		_, err := os.Stdout.Write(raw)
		return err
	}
	if human == nil {
		return nil
	}
	var out replyOutput
	human(&out)
	return out.err
}

func run(ctx context.Context, name string, args []string) (err error) {
	c := newCmd(ctx, name)
	defer func() {
		if c.help && errors.Is(err, errUsage) {
			fmt.Fprint(os.Stderr, c.helpText.String())
			err = nil // -h printed the flags: no "usage" line after them, and success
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
		_, err := fmt.Print(helpFor(args))
		return err
	case "version", "--version":
		return versionCmd(c, args, os.Stdout)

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
			// A daemon restarting its networking does not answer status
			// but still holds the home's lock and takes a stop.
			if _, err := os.Stat(c.home); err != nil || daemon.WaitStopped(c.home, 0) {
				_, err := fmt.Println("not running")
				return err
			}
		}
		if err := stopDaemon(c, cl); err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "stopped; the next a2p2 command on this machine starts it again")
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
		// An unset variable in a launcher must not give a worker the tools
		// of a full agent.
		given := false
		c.fs.Visit(func(f *flag.Flag) { given = given || f.Name == "lead" })
		if given && *lead == "" {
			return usagef("--lead is empty; name the agent this worker is for")
		}
		// stdout belongs to the MCP protocol: all logging goes to stderr.
		slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
		var ready localapi.BriefStatus
		cl, err := daemon.ConnectWithStatus(ctx, c.home, &ready)
		if localapi.IsVersion(err) {
			// Serve anyway: every tool answers the refusal, which the model
			// can pass on, rather than a server the harness says failed.
			cl, err = daemon.Client(c.home), nil
		}
		if err != nil {
			return err
		}
		cwd := os.Getenv("CLAUDE_PROJECT_DIR")
		if cwd == "" {
			cwd, _ = os.Getwd()
		}
		return mcpshim.Run(ctx, cl, ready, *h, *label, cwd, *lead, version)

	case "hook":
		h := c.fs.String("harness", "", "harness running this hook")
		ev := c.fs.String("event", "", "hook event name")
		if err := c.fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return errUsage // run prints the flags on stderr and exits successfully
			}
			fmt.Fprintln(os.Stderr, "a2p2 hook:", c.flags.msg) // stderr only: a hook must never break a turn
			return nil
		}
		if c.fs.NArg() > 0 {
			// Refused as the parse errors are: a hook must never break a turn.
			fmt.Fprintln(os.Stderr, "a2p2 hook: a2p2 hook --harness NAME --event EVENT takes no other arguments")
			return nil
		}
		// Never start a daemon or wait for stdin when the socket is
		// absent. The unread call itself checks that the daemon answers,
		// without computing status on every turn.
		if daemon.CheckHome(c.home) != nil {
			return nil
		}
		if _, err := os.Lstat(daemon.SockPath(c.home)); err != nil {
			return nil
		}
		cl := daemon.Client(c.home)
		hctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		_ = harness.Hook(hctx, cl, *h, *ev, os.Stdin, os.Stdout)
		return nil

	case "install", "uninstall":
		target, o, err := installArgs(c.fs, name, args)
		if err != nil {
			return err
		}
		if o.Binary, err = os.Executable(); err != nil {
			return err
		}
		fn := harness.Install
		if name == "uninstall" {
			fn = harness.Uninstall
		}
		report, err := fn(target, o)
		if writeErr := printReport(os.Stdout, report); err == nil {
			return writeErr
		}
		return err

	case "doctor":
		return doctor(c, args)
	case "send":
		return send(c, args)
	case "fetch":
		return fetch(c, args)
	case "inbox":
		return inbox(c, args)
	case "wait":
		return waitCmd(c, args)
	case "history":
		return history(c, args)
	case "search":
		return search(c, args)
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
	case "ui":
		return uiCmd(c, args)
	case "allow":
		return allowCmd(c, args)
	}

	// Everything below talks to the daemon.
	switch name {
	case "status":
		return statusCmd(c, args)
	case "trace":
		return traceCmd(c, args)
	}
	return unknownCommand(name)
}

// The daemon's user errors are shared with the MCP tools. Point CLI callers
// to commands they can run here, preserving the original error category.
func cliError(err *localapi.Error) error {
	switch {
	case strings.HasPrefix(err.Msg, "no room ") && strings.HasSuffix(err.Msg, " here"):
		return fmt.Errorf("%w. Run a2p2 room list to see rooms on this machine", err)
	case strings.HasSuffix(err.Msg, " is not an agent id (label@node, as in peers)"):
		id := strings.TrimSuffix(err.Msg, " is not an agent id (label@node, as in peers)")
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

// permute moves flags before positional arguments, so a flag works on
// either side of them: "a2p2 install claude --dry-run" and "a2p2 trace ID
// --json". It asks fs which flags take a value, so "--wait 5" stays
// together wherever it appears. Everything after "--" is positional.
func permute(fs *flag.FlagSet, args []string) []string {
	return reorder(fs, args, false)
}

// knownFlagsFirst is permute for a command whose words are text (send):
// only the flags fs defines move before the text, with their values, so
// "send hello --to bob" is read as meant; any other word starting with a
// dash stays text once the text has begun (before it, Parse refuses an
// unknown flag). After "--" every word is text.
func knownFlagsFirst(fs *flag.FlagSet, args []string) []string {
	return reorder(fs, args, true)
}

// reorder moves flags before the other words; known: only those fs defines.
func reorder(fs *flag.FlagSet, args []string, known bool) []string {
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
		if f == nil && known && len(pos) > 0 {
			pos = append(pos, a)
			continue
		}
		flags = append(flags, a)
		if strings.Contains(a, "=") {
			continue
		}
		if f == nil {
			continue // Parse reports it
		}
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
			continue
		}
		if i+1 == len(args) {
			// Let Parse report the missing value. Our separator below
			// would otherwise supply a literal "--" as its argument.
			return flags
		}
		i++
		flags = append(flags, args[i])
	}
	return append(append(flags, "--"), pos...)
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }
