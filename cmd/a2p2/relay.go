package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// relayCmd reserves, releases and lists relay labels (D95): a label the
// person reserves here as the relay of their answers from elsewhere, as a
// chat bridge relays a button tap. Its entries are marked as the person's
// answer relayed, so reserving one is a person's act like a confirm: at a
// terminal, never in an agent's shell, and with no --person way around
// it. The daemon log records it. Listing needs neither.
func relayCmd(c *cmd, args []string) error {
	if err := c.fs.Parse(permute(c.fs, args)); err != nil {
		return errUsage
	}
	sub, rest := c.fs.Arg(0), c.fs.Args()
	if len(rest) > 0 {
		rest = rest[1:]
	}
	switch {
	case sub == "list" && len(rest) == 0:
		var r localapi.RelaysResp
		return c.call("relays", localapi.Empty{}, &r, func() {
			if len(r.Relays) == 0 {
				fmt.Println("No relay labels reserved.")
			}
			for _, x := range r.Relays {
				fmt.Printf("%s  reserved %s\n", x.Label, clock(x.Added))
			}
		})
	case (sub == "add" || sub == "remove") && len(rest) == 1:
	default:
		return usagef("a2p2 relay add LABEL | a2p2 relay remove LABEL | a2p2 relay list")
	}
	if err := personAtTerminal("relay " + sub); err != nil {
		return err
	}
	label := rest[0]
	if sub == "remove" {
		if err := c.call("relay_remove", localapi.RelayReq{Label: label}, &localapi.Empty{}, nil); err != nil {
			return err
		}
		if !*c.json {
			fmt.Printf("%s is no longer a relay: new messages under it are not marked as yours, and any agent may take the label.\n",
				node.EscapeDisplay(label))
		}
		return nil
	}
	fmt.Fprintf(os.Stderr, "Messages from this machine's agent %s will be marked as your answers, relayed by %s.\n"+
		"Reserve it only for a relay you run, such as a2p2-bridge; agents may not take the label.\n",
		node.EscapeDisplay(label), node.EscapeDisplay(label))
	if ask("Reserve "+node.EscapeDisplay(label)+" as your relay? Type yes: ") != "yes" {
		return errors.New("nothing reserved")
	}
	var r localapi.RelayResp
	return c.call("relay_add", localapi.RelayReq{Label: label}, &r, func() {
		if r.Already {
			fmt.Printf("%s was already your relay, since %s.\n", r.Label, clock(r.Added))
			return
		}
		fmt.Printf("%s is your relay. Only harness relay can register it now; a2p2 relay remove %s ends it.\n", r.Label, r.Label)
	})
}

// personAtTerminal refuses a person-only act (command) in an agent's
// shell or away from a terminal: the guards of confirm and ui, without
// the --person way around them.
func personAtTerminal(command string) error {
	if _, env := agentShell(); env != "" {
		return fmt.Errorf("a2p2 %s is for the person at this machine, and this shell belongs to an agent (%s is set). "+
			"Run it in your own terminal", command, env)
	}
	if !terminal() {
		return fmt.Errorf("%w: a2p2 %s is for the person at this machine, so it needs a terminal", errNoTerminal, command)
	}
	return nil
}
