package main

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

type mailboxTarget struct {
	label string
	id    string
}

func (m *mailboxTarget) set(value string) error {
	label, machine, qualified := strings.Cut(value, "@")
	if m.label != "" || !core.ValidLabel(label) {
		return errors.New("give one local agent label or ID")
	}
	if qualified {
		short := len(machine) == node.MinMachinePrefix && strings.Trim(machine, "0123456789abcdef") == ""
		if !short && !core.ValidNode(machine) {
			return errors.New("copy the exact agent ID from whoami")
		}
		m.id = value
	}
	m.label = label
	return nil
}

func (m mailboxTarget) checkID(id string) error {
	if id == "" {
		return errors.New("the daemon reported an agent without an ID")
	}
	if m.id != "" && m.id != id {
		return &localapi.Error{User: true, Code: node.ErrorNotRegistered,
			Msg: "agent ID does not match the displayed ID on this machine. Check the exact ID with whoami in the receiving session"}
	}
	return nil
}

func statusCmd(c *cmd, args []string) error {
	var target mailboxTarget
	c.fs.Func("agent", "inspect `AGENT` by local label or exact ID without starting a daemon", target.set)
	listening := c.fs.Bool("listening", false, "with --agent, check only for an open inbox wait")
	all := c.fs.Bool("all", false, "list every room and agent, also the quiet ones")
	fp := c.fs.Bool("fingerprint", false, "print only this machine's full fingerprint, to send to the other admin")
	if err := c.fs.Parse(permute(c.fs, args)); err != nil || c.fs.NArg() > 0 {
		return usagef("a2p2 status takes no arguments. Use [--all | --agent AGENT [--listening] | --fingerprint] [--json]")
	}
	if *all && (*fp || *listening) {
		return flagError("--all cannot be combined with --listening or --fingerprint")
	}
	if target.label != "" {
		if *fp {
			return flagError("--agent cannot be combined with --fingerprint")
		}
		if *listening {
			return agentListening(c, target)
		}
		return agentStatus(c, target, *all, c.stdout())
	}
	if *listening {
		return flagError("--listening requires --agent AGENT")
	}
	if !*fp {
		return status(c, *all)
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	st, err := cl.BriefStatus(c.ctx)
	if err != nil {
		return err
	}
	if *c.json {
		return writeJSON(c.stdout(), map[string]string{"node": st.Node, "fingerprint": node.Fingerprint(st.Node)})
	}
	_, err = fmt.Fprintln(c.stdout(), node.Fingerprint(st.Node))
	return err
}

func status(c *cmd, all bool) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	var st localapi.Status
	raw, err := cl.CallRaw(c.ctx, "status", localapi.StatusReq{}, &st)
	if err != nil {
		return err
	}
	if *c.json && !all {
		return newJSONEncoder(c.stdout()).Encode(shorten(st, time.Now()))
	}
	return c.writeReply(raw, func(out io.Writer) {
		fmt.Fprintf(out, "machine  %s (%s)  a2p2 %s  pid %d\n", display.EscapeDisplay(st.Name), machineShown(st.Node, st.IDShared), st.Version, st.PID)
		if _, line := daemonVersionNote(st.Version, version); line != "" {
			fmt.Fprintln(out, "         "+line)
		}
		if f := st.Storage; f != nil {
			fmt.Fprintf(out, "WARNING  %s, since %s. %s\n", display.EscapeDisplay(f.Text), clock(f.Since), f.Fix)
		}
		for _, l := range st.Clock {
			fmt.Fprintln(out, "WARNING  "+l)
		}
		printNetwork(out, st)
		if st.Waiting > 0 {
			fmt.Fprintf(out, "requests %d pending. Run a2p2 confirm to review.\n", st.Waiting)
		}
		if st.Questions > 0 {
			fmt.Fprintf(out, "questions %d waiting for the person. Run a2p2 doctor to see them.\n", st.Questions)
		}
		for _, l := range joiningLines(st) {
			fmt.Fprintln(out, "joining  "+l)
		}
		if len(st.Permissions) > 0 {
			fmt.Fprintln(out, "allowed  by you (a2p2 allow list marks it as read, a2p2 allow stop ends it)")
			printPermissions(out, st.Permissions)
		}
		fmt.Fprintf(out, "files    %s held of %s on this machine\n", display.FormatBytes(st.Files.Held), display.FormatBytes(st.Files.Budget))
		if nearFileBudget(st.Files.Held, st.Files.Budget) {
			fmt.Fprintln(out, "WARNING  machine file budget at least 90% used. Run a2p2 help files to manage usage.")
		}
		if st.Files.Unknown > 0 {
			fmt.Fprintf(out, "         %d unknown files (%s) under blobs/ in the state directory, left alone: a2p2 did not write them\n", st.Files.Unknown, display.FormatBytes(st.Files.UnknownBytes))
		}
		if st.UIFault != "" {
			fmt.Fprintln(out, "ui       off: "+display.EscapeDisplay(st.UIFault))
		} else {
			fmt.Fprintln(out, "ui       run a2p2 ui to open the local page")
		}
		if st.Door != nil {
			fmt.Fprintln(out, "door     "+doorLine(*st.Door))
		}
		if u := st.Unattended; u != nil {
			fmt.Fprintln(out, "person   "+personUseText(*u))
		}
		for _, w := range homeWarnings(c.home) {
			fmt.Fprintln(out, "WARNING  "+display.EscapeDisplay(w))
		}
		fmt.Fprintln(out, "rooms")

		labels := make(map[string]int, len(st.Rooms))
		for _, r := range st.Rooms {
			labels[display.LabelKey(r.Label)]++
		}
		quiet := 0
		for _, r := range st.Rooms {
			nearBudget := roomNearBudget(r)
			if r.Quiet && !all && !nearBudget {
				quiet++
				continue
			}
			name := display.EscapeDisplay(r.Label)
			if labels[display.LabelKey(r.Label)] > 1 {
				name += " (" + r.ID + ")"
			}
			files := ""
			if r.Files != nil {
				files = fmt.Sprintf("  files: %s, %s held", r.Files.Mode, display.FormatBytes(r.Files.Held))
				if r.Files.Budget > 0 {
					files += " of " + display.FormatBytes(r.Files.Budget)
				}
			}
			fmt.Fprintf(out, "  %-20s machines: %d%s\n", name, len(r.Members), files)
			if nearBudget {
				fmt.Fprintln(out, "    WARNING  room file budget at least 90% used. Run a2p2 help files to manage usage.")
			}
			if r.MayBeRemoved {
				fmt.Fprintln(out, "    "+node.MaybeRemovedText)
			} else if at, err := time.Parse(time.RFC3339, r.AloneSince); err == nil {
				fmt.Fprintln(out, "    "+node.AloneText(at))
			}
			if r.RecordForks > 0 {
				fmt.Fprintln(out, "    "+node.RecordForkText(r.RecordForks))
			}
		}
		if quiet > 0 {
			fmt.Fprintf(out, "  and %d more %s with nothing new (a2p2 status --all lists all)\n", quiet, plural(quiet, "room"))
		}
		for _, q := range st.Quarantined {
			fmt.Fprintf(out, "  %-20s %s\n", display.EscapeDisplay(q.Label)+" ("+q.ID+")", node.QuarantineText)
			fmt.Fprintln(out, "    why: "+display.EscapeDisplay(q.Reason))
			fmt.Fprintln(out, "    fix: "+node.QuarantineFix(q.ID, q.ID == st.Local))
		}
		printAgents(out, st, all)
		if len(st.Peers) > 0 {
			fmt.Fprintln(out, "other machines")
			for _, p := range st.Peers {
				_, heard := presenceOf(p, st)
				fmt.Fprintf(out, "  %-16s %s  %s  %s\n", display.EscapeDisplay(p.Name), machineShown(p.Node, p.IDShared), escapeAll(p.Addrs, ","), heard)
				if h := heldText(p.Held); h != "" {
					fmt.Fprintln(out, "    "+h)
				}
				who := cmp.Or(p.Name, machineShown(p.Node, p.IDShared))
				if p.NoAnswer != nil {
					fmt.Fprintln(out, "    "+p.NoAnswer.Text)
				}
				if p.OtherVersion {
					fmt.Fprintln(out, "    "+node.OtherVersionText(who))
				}
				for _, m := range p.Mismatches {
					fmt.Fprintln(out, "    "+node.MismatchText(m, who))
				}
			}
		}
	})
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

func roomNearBudget(r localapi.Room) bool {
	return r.Files != nil && nearFileBudget(r.Files.Held, r.Files.Budget)
}

func nearFileBudget(held, budget int64) bool {
	return budget > 0 && held >= budget-budget/10
}
