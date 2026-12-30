package main

import (
	"errors"
	"fmt"
	"io"
	neturl "net/url"
	"os"
	"slices"
	"strings"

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

// shellHarnesses names every harness around this shell. Codex started by Claude
// Code gives its shells the variables of both, and nothing tells which is the
// inner one. AI_AGENT names no harness, so it counts only alone.
func shellHarnesses() (names []string) {
	for _, a := range agentShells {
		if getenv(a.env) != "" && !slices.Contains(names, a.harness) && (a.env != "AI_AGENT" || len(names) == 0) {
			names = append(names, a.harness)
		}
	}
	return names
}

// shellSession is the harness session of this shell, if it is known.
func shellSession() localapi.Session {
	if hs := shellHarnesses(); len(hs) == 1 {
		return harness.SessionOf(hs[0], "", getenv)
	}
	return localapi.Session{}
}

// pageBytes is what an agent in this shell can read of a command's output.
func pageBytes() int {
	n := node.AgentPageBytes("")
	for _, h := range shellHarnesses() {
		n = min(n, node.AgentPageBytes(h))
	}
	return n
}

func agentDir() string {
	if d := getenv("CLAUDE_PROJECT_DIR"); d != "" {
		return d
	}
	d, _ := os.Getwd()
	return d
}

func (c *cmd) asSet() bool { return c.flagSet("as") }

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
		req := localapi.RegisterReq{Harness: node.CLIHarness, Label: *c.as}
		if command == "wait" || command == "inbox" && writes {
			req.Session = shellSession() // which may still need this name
		}
		return req, "", nil
	case *c.person:
		if err := c.checkPersonFlag(); err != nil {
			return localapi.RegisterReq{}, "", err
		}
		if !c.attended() {
			person.Unattended = command
		}
		return person, "", nil
	}
	if h, env := agentShell(); h != "" {
		label := getenv("A2P2_NAME")
		if hs := shellHarnesses(); len(hs) > 1 {
			if label == "" {
				return localapi.RegisterReq{}, "", insideTwo(hs)
			}
			return localapi.RegisterReq{Harness: node.CLIHarness, Label: label}, "A2P2_NAME", nil
		}
		if label == "" {
			label = c.shellLabel
		}
		req := localapi.RegisterReq{Harness: h, Label: label, Cwd: agentDir(), Shell: true, Session: shellSession()}
		if c.nameSession != "" {
			req.Label, req.NameSession, env = c.nameSession, true, ""
		}
		return req, env, nil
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

func insideTwo(harnesses []string) error {
	return fmt.Errorf("this shell has the variables of %s, one started by the other, so a2p2 cannot tell which of them you are. "+
		"Add --as NAME to each command, with your own name", strings.Join(harnesses, " and "))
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
	if err := c.onlyPerson("ui", "gives the page that acts as the person"); err != nil {
		return err
	}
	var u localapi.UIResp
	if err := c.call("ui", nil, &u, nil); err != nil {
		return err
	}
	remote := getenv("SSH_CONNECTION") != ""
	return showUI(c.stdout(), c.stderr(), u.URL, *printOnly || remote, remote, openURL)
}

// onlyPerson is the rule of a command that acts as the person and for no agent:
// it runs in the person's own terminal, or with --person, which status counts.
func (c *cmd) onlyPerson(command, does string) error {
	if err := c.checkPersonFlag(); err != nil {
		return err
	}
	if h, env := agentShell(); h != "" {
		return fmt.Errorf("a2p2 %s %s. This shell belongs to an agent (%s is set). "+
			"Open a separate terminal outside the agent. This shell refuses --person", command, does, env)
	}
	if c.attended() {
		return nil
	}
	if *c.person {
		cl, err := c.client()
		if err != nil {
			return err
		}
		req := localapi.RegisterReq{Harness: "human", Label: "human", Unattended: command}
		return cl.Call(c.ctx, "register", req, &store.Agent{})
	}
	return fmt.Errorf("%w: a2p2 %s %s, so it needs a terminal (over SSH, ssh -t gives the command one). "+
		"A script that must have it adds --person, which status counts", errNoTerminal, command, does)
}

func (c *cmd) checkPersonFlag() error {
	if *c.person {
		if _, env := agentShell(); env != "" {
			return refusal(node.ErrorNotAllowed, "--person is refused because this shell belongs to an agent (%s is set). For a person-only command, open a separate terminal outside the agent", env)
		}
	}
	return nil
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
	if err := cl.Call(c.ctx, "register", req, &a); err != nil {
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
	if a.AlsoUsed != "" {
		fmt.Fprintln(c.stderr(), a.AlsoUsed)
	}
	if a.Unnamed && c.asSet() {
		fmt.Fprintf(c.stderr(), "--as %s holds for this command only. A sub-agent leaves it so and gives --as each time. "+
			"The main agent of a session can give its MCP tools and hooks this name too: a2p2 whoami --name %[1]s\n", a.Label)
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
		fmt.Fprintln(note, "This shell is over SSH, so the page is on the other side of the connection. On your own computer, run "+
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
	return fmt.Sprintf("--person used %d time(s) by an unattended script since the daemon started, last %s (a2p2 %s)",
		u.Count, clock(u.Last), display.EscapeDisplay(u.Command))
}
