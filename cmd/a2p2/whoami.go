package main

import (
	"errors"
	"fmt"

	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/node"
)

// whoami is the MCP tool's name for status --agent of the agent this shell is.
// With --name it names the session, as that tool does.
func whoami(c *cmd, args []string) error {
	all := c.fs.Bool("all", false, "list every room, also the quiet ones")
	name := c.fs.String("name", "", "name this session: its MCP tools, shell commands and hooks then share the inbox of `NAME`")
	if err := c.fs.Parse(permute(c.fs, args)); err != nil || c.fs.NArg() > 0 || *name != "" && (c.asSet() || *c.person) {
		return usagef("a2p2 whoami [--all] [--name NAME | --as LABEL]: takes no other arguments")
	}
	if *name != "" {
		if err := sessionCanBeNamed(*name); err != nil {
			return err
		}
		*c.as, c.naming = *name, node.NameSet
	}
	a, err := c.registerActor("whoami", false)
	if err != nil {
		return err
	}
	return agentStatus(c, mailboxTarget{label: a.Label}, *all, c.stdout())
}

func sessionCanBeNamed(name string) error {
	h, _ := agentShell()
	if h == "" {
		return errors.New("--name is for an agent's shell; anywhere else give --as LABEL")
	}
	if fixed := getenv("A2P2_NAME"); fixed != "" && fixed != name {
		return fmt.Errorf("A2P2_NAME=%s names this session; start it without that, or give --as LABEL for one command", fixed)
	}
	if harness.SessionOf(h, "", getenv).ID == "" {
		return errors.New("this shell does not know which session it is in; call the MCP tool whoami with a name, and give --as LABEL to shell commands")
	}
	return nil
}
