package main

import (
	"bufio"
	"context"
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

func agentListening(c *cmd, target mailboxTarget) error {
	label := target.label

	var st struct {
		Agents []struct {
			ID        string `json:"id"`
			Label     string `json:"label"`
			Listening bool   `json:"listening"`
		} `json:"agents"`
		Listener *node.Listener `json:"listener"`
	}
	err := c.probeDaemon(func(ctx context.Context, cl *localapi.Client) error {
		return cl.Call(ctx, "status", localapi.StatusReq{LocalAgent: label}, &st)
	})
	if err != nil {
		return err
	}

	for _, a := range st.Agents {
		if a.Label != label {
			continue
		}

		if err := target.checkID(a.ID); err != nil {
			return err
		}
		if *c.json {
			return writeJSON(c.stdout(), struct {
				Agent     string         `json:"agent"`
				Listening bool           `json:"listening"`
				Listener  *node.Listener `json:"listener,omitempty"`
			}{a.ID, a.Listening, st.Listener})
		}
		state := "no open inbox wait"
		if a.Listening {
			state = "inbox wait open"
		}
		if st.Listener != nil {
			state = "listener: " + st.Listener.Text()
		}
		_, err := fmt.Fprintf(c.stdout(), "%s  %s\n", display.EscapeDisplay(a.ID), state)
		return err
	}
	return missingMailbox(label)
}

func missingMailbox(label string) error {
	return &localapi.Error{User: true, Code: node.ErrorNotRegistered,
		Msg: fmt.Sprintf("agent %s is not registered on this machine. Check the label and machine with whoami in the receiving session", label)}
}

func agentStatus(c *cmd, target mailboxTarget, all bool, out io.Writer) error {
	label := target.label
	cl, err := c.runningClient()
	if err != nil {
		return err
	}
	var view localapi.IdentityResp
	raw, err := cl.CallRaw(c.ctx, "identity", localapi.IdentityReq{Label: label}, &view)
	if err != nil {
		return agentStatusError(label, err)
	}
	if err := target.checkID(view.Agent); err != nil {
		return err
	}
	rooms, quiet, level := view.Rooms, 0, ""
	if !all {
		rooms, quiet, level = shownRooms(view.Rooms)
	}
	if *c.json {
		if quiet == 0 {
			_, err := out.Write(raw)
			return err
		}
		view.Rooms = rooms
		return writeJSON(out, struct {
			localapi.IdentityResp
			QuietRooms int `json:"quiet_rooms"`
		}{view, quiet})
	}
	w := bufio.NewWriter(out)
	fmt.Fprintf(w, "agent    %s\n", display.EscapeDisplay(view.Agent))
	if view.LastActive != "" {
		fmt.Fprintf(w, "active   %s\n", clock(view.LastActive))
	}
	if view.Version != "" && view.Version != version {
		fmt.Fprintf(w, "builds   daemon %s, CLI %s\n", display.EscapeDisplay(view.Version), display.EscapeDisplay(version))
	}
	if view.Listener != nil {
		fmt.Fprintf(w, "listener %s\n", view.Listener.Text())
	}
	scoped := view.HasMarkedWait()
	hook := view.Listening && view.Listener != nil && view.Listener.Kind == node.ListenHook
	for _, r := range rooms {
		wait := "no open a2p2 wait"
		switch {
		case r.Wait != "":
			wait = "a2p2 wait " + r.Wait
		case scoped:
			wait = "no a2p2 wait shown"
		case hook && r.SkipsNewMessages():
			wait = "does not wake"
		case hook:
			wait = "addressed mail wakes it"
		case view.Listening:
			wait = "wait scope unknown"
		}
		if r.UnreadWithFilteredWait() {
			wait += " (check --from and --first)"
		} else if scoped && r.Unread > 0 && r.Wait == "" {
			wait += " (check --room)"
		} else if r.SkipsNewMessages() {
			wait += " (new messages go to skipped)"
		}
		line := fmt.Sprintf("  %-20s level %-9s ", display.EscapeDisplay(r.Label), r.Level)
		if n := r.SplitUnread(); n != "" {
			line += n + "  "
		}
		line += wait
		if age := compactAge(r.OldestUnread); r.Unread > 0 && age != "" {
			line += "  oldest " + age
		}
		fmt.Fprintln(w, line)
	}
	if quiet > 0 {
		if level != "" {
			level = " at level " + level
		}
		fmt.Fprintf(w, "  %d quiet %s%s (--all lists them)\n", quiet, plural(quiet, "room"), level)
	}
	if view.Listening && view.Listener == nil {
		fmt.Fprintln(w, "An inbox wait is open. It may belong to another session.")
	}
	return w.Flush()
}

func agentStatusError(label string, err error) error {
	var e *localapi.Error
	if !errors.As(err, &e) {
		return probeError(err)
	}
	if e.Code == node.ErrorNotRegistered {
		return missingMailbox(label)
	}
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
		printNetwork(out, st)
		if st.Waiting > 0 {
			fmt.Fprintf(out, "requests %d pending. Run a2p2 confirm to review.\n", st.Waiting)
		}
		printJoining(out, st)
		if len(st.Permissions) > 0 {
			fmt.Fprintln(out, "allowed  while you were away (a2p2 allow dismiss marks it as read, a2p2 allow stop ends it)")
			printPermissions(out, st.Permissions)
		}
		fmt.Fprintf(out, "files    %s held of %s on this machine\n", sizeText(st.Files.Held), sizeText(st.Files.Budget))
		if st.Files.Unknown > 0 {
			fmt.Fprintf(out, "         %d unknown files (%s) under blobs/ in the state directory, left alone: a2p2 did not write them\n", st.Files.Unknown, sizeText(st.Files.UnknownBytes))
		}
		if st.UIFault != "" {
			fmt.Fprintln(out, "ui       off: "+display.EscapeDisplay(st.UIFault))
		} else {
			fmt.Fprintln(out, "ui       run a2p2 ui to open the local page")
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
			if r.Quiet && !all {
				quiet++
				continue
			}
			name := display.EscapeDisplay(r.Label)
			if labels[display.LabelKey(r.Label)] > 1 {
				name += " (" + r.ID + ")"
			}
			files := ""
			if r.Files != nil {
				files = fmt.Sprintf("  files: %s, %s held", r.Files.Mode, sizeText(r.Files.Held))
			}
			fmt.Fprintf(out, "  %-20s machines: %d%s\n", name, len(r.Members), files)
			if r.MayBeRemoved {
				fmt.Fprintln(out, "    "+node.MaybeRemovedText)
			}
			if r.RecordForks > 0 {
				fmt.Fprintln(out, "    "+node.RecordForkText(r.RecordForks))
			}
		}
		if quiet > 0 {
			fmt.Fprintf(out, "  and %d quiet %s (a2p2 status --all lists all)\n", quiet, plural(quiet, "room"))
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
				heard := "not heard from in this run"
				if p.LastHeard != "" {
					heard = "last heard " + clock(p.LastHeard)
				}

				if p.LastHeard == "" && p.Joined != "" {
					heard = "joined " + clock(p.Joined) + ", not heard from yet"
				}
				if quietSince(p.LastHeard) {

					heard = "not answering since " + clock(p.LastHeard) + "; a2p2 net check tries it now"
				}
				if p.WaitsConfirm {

					heard = "waits for your a2p2 confirm"
				}
				fmt.Fprintf(out, "  %-16s %s  %s  %s\n", display.EscapeDisplay(p.Name), machineShown(p.Node, p.IDShared), escapeAll(p.Addrs, ","), heard)
				if h := heldText(p.Held); h != "" {
					fmt.Fprintln(out, "    "+h)
				}
				who := p.Name
				if who == "" {
					who = machineShown(p.Node, p.IDShared)
				}
				for _, m := range p.Mismatches {
					fmt.Fprintln(out, "    "+node.MismatchText(m, who))
				}
			}
		}
	})
}

func quietSince(lastHeard string) bool {
	at, err := time.Parse(time.RFC3339, lastHeard)
	return err == nil && time.Since(at) > node.QuietAfter
}

// shownRooms leaves the quiet rooms out of an agent's list. level is what
// those left out are read at, if they agree.
func shownRooms(rooms []node.IdentityRoom) (shown []node.IdentityRoom, quiet int, level string) {
	shown = []node.IdentityRoom{}
	for _, r := range rooms {
		switch {
		case !r.Quiet:
			shown = append(shown, r)
			continue
		case quiet == 0:
			level = r.Level
		case level != r.Level:
			level = ""
		}
		quiet++
	}
	return shown, quiet, level
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}
