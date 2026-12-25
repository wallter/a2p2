package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/mcpshim"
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
	var rep reported
	if err != nil && !errors.Is(err, errWaitRanOut) && !errors.As(err, &ce) && !errors.As(err, &rep) {
		fmt.Fprintln(stderrFile(), "a2p2:", errorText(err))
	}
	if os.Args[1] == "daemon" {
		switch {
		case errors.Is(err, store.ErrOldSchema):
			os.Exit(daemon.ExitOldSchema)
		case errors.Is(err, store.ErrNewSchema):
			os.Exit(daemon.ExitNewSchema)
		case errors.Is(err, store.ErrNoUpgradeCopy):
			os.Exit(daemon.ExitNoUpgradeCopy)
		}
	}
	if code := exitStatus(err); code != 0 {
		os.Exit(code)
	}
}

func run(ctx context.Context, name string, args []string) (err error) {
	c := newCmd(ctx, name)
	if len(args) > 0 && helpHeads[name+" "+args[0]] != "" {
		c.sub = name + " " + args[0] // room list -h, net check -h
	}
	out := &printed{w: c.stdout()}
	c.out = out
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
		if *c.json && err != nil && !out.any {
			err = reportJSON(c.stdout(), err)
		}
	}()
	switch name {
	case "help", "-h", "--help":
		if len(args) > 0 && args[0] == "team" {
			return helpTeam(c.stdout(), args[1:])
		}
		if what := strings.Join(args, " "); what != "" && what != "all" && helpHeads[what] == "" {
			return unknownCommand(what)
		}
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

			if _, err := os.Stat(c.home); err != nil || daemon.ForgetCrash(c.home) {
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
		from, err := mcpshim.Resume()
		if err != nil {
			return err
		}
		var ready localapi.BriefStatus
		cl, err := daemon.ConnectWithStatus(ctx, c.home, &ready)
		if localapi.IsVersion(err) || err != nil && from != nil && ctx.Err() == nil { // a running session does not end for it

			cl, err = daemon.Client(c.home), nil
		}
		if err != nil {
			return err
		}
		cwd := os.Getenv("CLAUDE_PROJECT_DIR")
		if cwd == "" {
			cwd, _ = os.Getwd()
		}
		wakes := func() (bool, string) {
			cfg, err := daemon.LoadConfig(c.home)
			if err != nil || !harness.WakeInstalled(*h, harness.Options{}) {
				return false, ""
			}
			if cfg.Wake == daemon.WakeOff {
				return false, `Mail does not wake this session: "wake" is "off" in a2p2's config.json.`
			}
			return harness.Wakes(*h, cfg.Wake), ""
		}
		return mcpshim.Run(ctx, cl, ready, *h, *label, cwd, *lead, version, harness.ServerSession(*h), wakes, newDaemonStarter(ctx, cl, c.home).daemon(), from)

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
		cfg, err := daemon.LoadConfig(c.home)
		if err != nil {
			cfg.Wake = daemon.WakeOff
		}
		cl := daemon.Client(c.home)
		if *ev == harness.PromptEvent {
			c.hookPrompt(cl, *h)
			return nil
		}
		if *ev == harness.WakeEvent {
			in := c.hookInput()
			agent, session := c.hookAgent(cl, *h, cfg.Wake, in)
			return c.hookWake(cl, *h, agent, session, in)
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
	case "backup":
		return backupCmd(c, args)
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
	case "remote":
		return remoteCmd(c, args)
	case "status", "peers":
		return statusCmd(c, args)
	case "sessions":
		return sessionsCmd(c, args)
	case "whoami":
		return whoami(c, args)
	case "trace":
		return traceCmd(c, args)
	}
	return unknownCommand(name)
}
