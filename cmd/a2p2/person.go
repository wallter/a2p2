package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	neturl "net/url"
	"os"
	"path/filepath"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

var getenv = os.Getenv

var agentShells = []struct{ env, harness string }{
	{"CLAUDECODE", "claude"},
	{"CLAUDE_CODE_ENTRYPOINT", "claude"},
	{"CODEX_THREAD_ID", "codex"},
	{"CODEX_SANDBOX", "codex"},
	{"GEMINI_CLI", "gemini"},
	{"OPENCODE", "opencode"},
	{"CURSOR_AGENT", "cursor"},
	{"ANTIGRAVITY_AGENT", "agy"},
	{"HERMES_SESSION_ID", "hermes"},
	{"AI_AGENT", "agent"},
}

func agentShell() (name, env string) {
	for _, a := range agentShells {
		if getenv(a.env) != "" {
			return a.harness, a.env
		}
	}
	return "", ""
}

func agentDir() string {
	if d := getenv("CLAUDE_PROJECT_DIR"); d != "" {
		return d
	}
	d, _ := os.Getwd()
	return d
}

func agentDirName() string { return filepath.Base(agentDir()) }

func (c *cmd) asSet() bool {
	set := false
	c.fs.Visit(func(f *flag.Flag) { set = set || f.Name == "as" })
	return set
}

var errNoTerminal = errors.New("not at a terminal")

var stderrTerminal = func() bool { return isTerminalFile(os.Stderr) }

func (c *cmd) attended() bool {
	return c.isTerminal() || stderrTerminal()
}

func (c *cmd) actor(command string, writes bool) (localapi.RegisterReq, string, error) {
	person := localapi.RegisterReq{Harness: "human", Label: "human"}
	switch {
	case c.asSet() && *c.as == "":
		return localapi.RegisterReq{}, "", usagef("--as needs a label, such as --as build-bot; leave it out to act as the person at a terminal")
	case *c.as != "" && *c.person:
		return localapi.RegisterReq{}, "", usagef("give --as LABEL or --person, not both")
	case *c.as != "":
		if h, _ := agentShell(); h != "" && getenv("A2P2_NAME") == "" {
			naming := c.naming
			if naming == "" && (command == "wait" || command == "inbox" && writes) {
				naming = node.NameFirst // who reads the mail of X is X
			}
			if s := harness.SessionOf(h, "", getenv); s.ID != "" && naming != "" {
				return localapi.RegisterReq{Harness: h, Label: *c.as, Cwd: agentDir(), Shell: true, Session: s, Name: naming}, "", nil
			}
		}
		return localapi.RegisterReq{Harness: "cli", Label: *c.as}, "", nil
	case *c.person:
		if h, _ := agentShell(); h != "" || !c.attended() {
			person.Unattended = command
		}
		return person, "", nil
	}
	if h, env := agentShell(); h != "" {

		label := getenv("A2P2_NAME")
		if label == "" {
			label = c.shellLabel
		}
		return localapi.RegisterReq{Harness: h, Label: label, Cwd: agentDir(), Shell: true,
			Session: harness.SessionOf(h, "", getenv)}, env, nil
	}
	if writes && !c.attended() {
		peek := ""
		if command == "inbox" {
			peek = "; --peek reads without marking anything seen"
		}
		return localapi.RegisterReq{}, "", fmt.Errorf("%w: a2p2 %s acts as the person at this machine, so it needs a terminal. "+
			"An agent or script names itself with --as LABEL; a script that must act as the person adds --person, "+
			"which status counts%s", errNoTerminal, command, peek)
	}
	return person, "", nil
}

func uiCmd(c *cmd, args []string) error {
	printOnly := c.fs.Bool("print", false, "print the page's address, which works once within 30 seconds, and open nothing")
	if err := c.fs.Parse(permute(c.fs, args)); err != nil {
		return errUsage
	}
	if c.fs.NArg() > 0 {
		return usagef("a2p2 ui [--print]: takes no arguments")
	}
	switch {
	case *c.json:
		return usagef("a2p2 ui prints the address and nothing else; it does not take --json")
	case c.asSet():
		return usagef("a2p2 ui gives the person's page; it takes no --as")
	}
	h, env := agentShell()
	if !*c.person {
		if h != "" {
			return fmt.Errorf("a2p2 ui gives the page that acts as the person, and this shell belongs to an agent (%s is set). "+
				"A person runs it in their own terminal, or adds --person, which status counts", env)
		}
		if !c.attended() {
			return fmt.Errorf("%w: a2p2 ui gives the page that acts as the person, and so does the address it prints, "+
				"so it needs a terminal (over SSH, ssh -t gives the command one). "+
				"A script that must have it adds --person, which status counts", errNoTerminal)
		}
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	if *c.person && (h != "" || !c.attended()) {
		req := localapi.RegisterReq{Harness: "human", Label: "human", Unattended: "ui"}
		if err := cl.Call(c.ctx, "register", req, &store.Agent{}); err != nil {
			return err
		}
	}
	var u localapi.UIResp
	if err := c.call("ui", nil, &u, nil); err != nil {
		return err
	}
	remote := !*printOnly && getenv("SSH_CONNECTION") != ""
	return showUI(c.stdout(), c.stderr(), u.URL, *printOnly || remote, remote, openURL)
}

var openURL = openBrowser

func (c *cmd) who(command string, writes bool) (string, error) {
	a, err := c.registerActor(command, writes)
	return a.ID, err
}

func (c *cmd) optionalWho(command string, required bool) (string, error) {
	if required || c.asSet() || *c.person {
		return c.who(command, false)
	}
	return "", nil
}

func (c *cmd) registerActor(command string, writes bool) (localapi.RegisterResp, error) {
	var a localapi.RegisterResp
	req, shell, err := c.actor(command, writes)
	if err != nil {
		return a, err
	}
	cl, err := c.client()
	if err != nil {
		return a, err
	}
	ctx := c.ctx
	if c.registerFor > 0 {
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, c.registerFor)
		defer stop()
	}
	if err := cl.Call(ctx, "register", req, &a); err != nil {
		return localapi.RegisterResp{}, err
	}
	if shell != "" && !c.namedActor {
		c.namedActor, c.shellLabel = true, a.Label // a wait registers again each round
		fmt.Fprintf(c.stderr(), "acting as %s (%s is set: an agent's shell; --as LABEL to act as another)\n", display.EscapeDisplay(a.ID), shell)
		if command == "wait" && a.NewHere {
			fmt.Fprintln(c.stderr(), "no agent was in this folder: only mail to this new name ends the wait")
		}
	}
	if a.Named {
		fmt.Fprintf(c.stderr(), "this session is now %s, also for its MCP tools and hooks (a2p2 whoami --name NAME changes that)\n", a.Label)
	}
	if a.Before != "" {
		fmt.Fprintf(c.stderr(), "mail for %s, its name before, stays there (%d unread): a2p2 inbox --as %[1]s\n", a.Before, a.BeforeUnread)
	}
	return a, nil
}

func showUI(w, note io.Writer, url string, printOnly, remote bool, open func(string) error) error {
	if _, err := fmt.Fprintln(w, url); err != nil {
		return err
	}
	fmt.Fprintln(note, "This address opens the page once, within 30 seconds. Run a2p2 ui again for a new one.")
	if remote {
		port := "PORT"
		if u, err := neturl.Parse(url); err == nil && u.Port() != "" {
			port = u.Port()
		}
		fmt.Fprintln(note, "This shell is over SSH, so no browser was opened on this computer. On your own computer, run "+
			"ssh -L "+port+":127.0.0.1:"+port+" with this host, then open the address there.")
	}
	if printOnly {
		return nil
	}
	if err := open(url); err != nil {
		return fmt.Errorf("could not open a browser (%v); open the address printed above within 30 seconds", err)
	}
	return nil
}

func personUseText(u localapi.Unattended) string {
	return fmt.Sprintf("--person used %d time(s) away from a terminal or in an agent's shell since the daemon started, last %s (a2p2 %s)",
		u.Count, clock(u.Last), display.EscapeDisplay(u.Command))
}
