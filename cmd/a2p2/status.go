package main

// a2p2 status: this machine's rooms, agents, peers and network; --fingerprint prints its full node id alone.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// The read-only API takes a label. A pasted ID also constrains the reply
// to the machine shown by whoami, including the full key on collisions.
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
		short := len(machine) == 8 && strings.Trim(machine, "0123456789abcdef") == ""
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

// statusCmd is a2p2 status; --fingerprint prints this machine's full node
// id alone, in groups of four as confirm shows a joiner's, so a person can
// send it to the other admin.
func statusCmd(c *cmd, args []string) error {
	var target mailboxTarget
	c.fs.Func("agent", "inspect `AGENT` by local label or exact ID without starting a daemon", target.set)
	listening := c.fs.Bool("listening", false, "with --agent, check only for an open inbox wait")
	fp := c.fs.Bool("fingerprint", false, "print only this machine's full fingerprint, to send to the other admin")
	if err := c.fs.Parse(permute(c.fs, args)); err != nil || c.fs.NArg() > 0 {
		return usagef("a2p2 status takes no arguments. Use [--agent AGENT [--listening] | --fingerprint] [--json]")
	}
	if target.label != "" {
		if *fp || *c.as != "" || *c.person {
			return flagError("--agent cannot be combined with --fingerprint, --as or --person")
		}
		if *listening {
			return agentListening(c, target)
		}
		return agentStatus(c, target, os.Stdout)
	}
	if *listening {
		return flagError("--listening requires --agent AGENT")
	}
	if !*fp {
		return status(c)
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	st, err := cl.BriefStatus(c.ctx)
	if err != nil {
		return err
	}
	if *c.json { // just the node and its fingerprint, never the rest of status
		return writeJSON(os.Stdout, map[string]string{"node": st.Node, "fingerprint": node.Fingerprint(st.Node)})
	}
	_, err = fmt.Fprintln(os.Stdout, node.Fingerprint(st.Node))
	return err
}

// agentListening is a snapshot of the running daemon (D136). A normal
// client connection would start a daemon and change what we observe.
func agentListening(c *cmd, target mailboxTarget) error {
	label := target.label
	// Older API 2 daemons ignore local_agent. Decode only the fields
	// needed to select one registration, even with a full status reply.
	var st struct {
		Node          string   `json:"node"`
		IDShared      bool     `json:"id_shared"`
		Features      []string `json:"features"`
		AgentsOmitted int      `json:"agents_omitted"`
		Agents        []struct {
			ID        string `json:"id"`
			Label     string `json:"label"`
			Listening bool   `json:"listening"`
		} `json:"agents"`
	}
	err := c.probeDaemon(func(ctx context.Context, cl *localapi.Client) error {
		return cl.Call(ctx, "status", localapi.StatusReq{LocalAgent: label}, &st)
	})
	if err != nil {
		return err
	}
	// Exact registration replies postdate listening. In full status,
	// inbox_filters and listening were introduced together (D117).
	supported := st.Agents != nil
	if st.Node != "" {
		supported = slices.Contains(st.Features, localapi.FeatureInboxFilters)
	}
	if !supported {
		return &localapi.Error{User: true, Code: node.ErrorVersion, Msg: "the running daemon does not report open waits"}
	}
	for _, a := range st.Agents {
		if a.Label != label {
			continue
		}
		// Older full status lists stored short IDs even on a collision.
		if st.IDShared && core.ValidNode(st.Node) && a.ID == core.AgentID(label, st.Node) {
			a.ID = label + "@" + st.Node
		}
		if err := target.checkID(a.ID); err != nil {
			return err
		}
		if *c.json {
			return writeJSON(os.Stdout, struct {
				Agent     string `json:"agent"`
				Listening bool   `json:"listening"`
			}{a.ID, a.Listening})
		}
		state := "no open inbox wait"
		if a.Listening {
			state = "inbox wait open"
		}
		_, err := fmt.Fprintf(os.Stdout, "%s  %s\n", node.EscapeDisplay(a.ID), state)
		return err
	}
	if st.AgentsOmitted > 0 {
		return &localapi.Error{User: true, Code: node.ErrorVersion, Msg: "the running daemon returned an incomplete agent list"}
	}
	return missingMailbox(label)
}

func missingMailbox(label string) error {
	return &localapi.Error{User: true, Code: node.ErrorNotRegistered,
		Msg: fmt.Sprintf("agent %s is not registered on this machine. Check the label and machine with whoami in the receiving session", label)}
}

// agentStatus observes the mailbox without registering as the agent.
func agentStatus(c *cmd, target mailboxTarget, out io.Writer) error {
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
	if *c.json {
		_, err := out.Write(raw)
		return err
	}
	w := bufio.NewWriter(out)
	fmt.Fprintf(w, "agent    %s\n", node.EscapeDisplay(view.Agent))
	if view.Version != "" && view.Version != version {
		fmt.Fprintf(w, "builds   daemon %s, CLI %s\n", node.EscapeDisplay(view.Version), node.EscapeDisplay(version))
	}
	scoped := view.HasMarkedWait()
	for _, r := range view.Rooms {
		wait := "no open a2p2 wait"
		switch {
		case r.Wait != "":
			wait = "a2p2 wait " + r.Wait
		case scoped:
			wait = "no a2p2 wait shown"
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
		fmt.Fprintf(w, "  %-20s level %-9s %d unread  %s\n", node.EscapeDisplay(r.Label), r.Level, r.Unread, wait)
	}
	if view.Listening {
		fmt.Fprintln(w, "An inbox wait is open. It may belong to another session.")
	}
	return w.Flush()
}

// Only errors from the identity call describe the state of the daemon.
func agentStatusError(label string, err error) error {
	var e *localapi.Error
	if !errors.As(err, &e) {
		return probeError(err)
	}
	if e.Code == node.ErrorNotRegistered {
		return missingMailbox(label)
	}
	// Earlier v2 daemons either lack identity or ignore Label and
	// reject the empty agent ID. Preserve any other refusal.
	if e.Unknown || (e.Code == node.ErrorInvalid && e.Msg == `"" is not an agent on this machine`) {
		return &localapi.Error{User: true, Code: node.ErrorVersion, Msg: "status --agent needs a daemon that supports identity by label. Try --listening to check for an open wait, or a2p2 version --daemon to compare builds."}
	}
	return err
}

func status(c *cmd) error {
	var st localapi.Status
	return c.call("status", localapi.StatusReq{}, &st, func(out io.Writer) {
		fmt.Fprintf(out, "machine  %s (%s)  a2p2 %s  pid %d\n", node.EscapeDisplay(st.Name), machineShown(st.Node, st.IDShared), st.Version, st.PID)
		if _, line := daemonVersionNote(st.Version, version); line != "" {
			fmt.Fprintln(out, "         "+line)
		}
		printNetwork(out, st)
		if st.Waiting > 0 {
			fmt.Fprintf(out, "requests %d pending. Run a2p2 confirm to review.\n", st.Waiting)
		}
		if len(st.Permissions) > 0 {
			fmt.Fprintln(out, "allowed  while you were away (a2p2 allow dismiss marks it as read, a2p2 allow stop ends it)")
			printPermissions(out, st.Permissions)
		}
		fmt.Fprintf(out, "files    %s held of %s on this machine\n", sizeText(st.Files.Held), sizeText(st.Files.Budget))
		if st.Files.Unknown > 0 {
			fmt.Fprintf(out, "         %d unknown files (%s) under blobs/ in the state directory, left alone: a2p2 did not write them\n", st.Files.Unknown, sizeText(st.Files.UnknownBytes))
		}
		if st.UIFault != "" {
			fmt.Fprintln(out, "ui       off: "+node.EscapeDisplay(st.UIFault))
		} else {
			fmt.Fprintln(out, "ui       run a2p2 ui to open the local page")
		}
		if u := st.Unattended; u != nil {
			fmt.Fprintln(out, "person   "+personUseText(*u))
		}
		for _, w := range homeWarnings(c.home) {
			fmt.Fprintln(out, "WARNING  "+node.EscapeDisplay(w))
		}
		for _, w := range daemon.ConfigWarnings(c.home) {
			fmt.Fprintln(out, "WARNING  "+node.EscapeDisplay(w))
		}
		fmt.Fprintln(out, "rooms")
		// Labels come from the rooms' creators, perhaps on other
		// machines: escaped, and compared as shown.
		labels := make(map[string]int, len(st.Rooms))
		for _, r := range st.Rooms {
			labels[node.LabelKey(r.Label)]++
		}
		for _, r := range st.Rooms {
			name := node.EscapeDisplay(r.Label)
			if labels[node.LabelKey(r.Label)] > 1 {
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
		for _, q := range st.Quarantined {
			fmt.Fprintf(out, "  %-20s %s\n", node.EscapeDisplay(q.Label)+" ("+q.ID+")", node.QuarantineText)
			fmt.Fprintln(out, "    why: "+node.EscapeDisplay(q.Reason))
			fmt.Fprintln(out, "    fix: "+node.QuarantineFix(q.ID, q.ID == st.Local))
		}
		fmt.Fprintln(out, "agents on this machine")
		if len(st.Agents) == 0 {
			fmt.Fprintln(out, "  none registered")
		}
		now := time.Now()
		allRecent, old := node.RecentAgents(st.Agents, now, len(st.Agents))
		agents := allRecent[:min(len(allRecent), maxStatusAgents)]
		for _, a := range agents {
			seen := a.LastSeen.Local().Format("Jan 02 15:04")
			when := "seen " + seen + " (no calls)"
			if !a.LastActive.IsZero() {
				active := a.LastActive.Local().Format("Jan 02 15:04")
				if a.LastActive.Truncate(time.Minute).Equal(a.LastSeen.Truncate(time.Minute)) {
					when = "active " + active
				} else {
					when = "seen " + seen + ", active " + active
				}
			}
			if a.Listening {
				when += ", listening"
			}
			fmt.Fprintf(out, "  %-32s %-8s %s\n", a.ID, a.Harness, when)
		}
		if omitted := len(st.Agents) - len(agents); omitted > 0 {
			days := int(node.AgentRecentFor / (24 * time.Hour))
			switch {
			case len(allRecent) <= maxStatusAgents:
				fmt.Fprintf(out, "  and %d not seen for %d days (a2p2 status --json lists them)\n", omitted, days)
			case old > 0:
				fmt.Fprintf(out, "  and %d more (%d not seen for %d days; a2p2 status --json lists all)\n", omitted, old, days)
			default:
				fmt.Fprintf(out, "  and %d more (a2p2 status --json lists all)\n", omitted)
			}
		}
		if len(st.Peers) > 0 {
			fmt.Fprintln(out, "other machines")
			for _, p := range st.Peers {
				heard := "not heard from in this run"
				if p.LastHeard != "" {
					heard = "last heard " + clock(p.LastHeard)
				}
				// A machine this machine has not heard from since it
				// joined: it joined, and has not been heard from yet
				// (D109).
				if p.LastHeard == "" && p.Joined != "" {
					heard = "joined " + clock(p.Joined) + ", not heard from yet"
				}
				if quietSince(p.LastHeard) {
					// the plain net check tries members' addresses under
					// the rules for them (D71)
					heard = "not answering since " + clock(p.LastHeard) + "; a2p2 net check tries it now"
				}
				if p.WaitsConfirm {
					// Its join waits for this machine's person: what
					// they are to do, beside the machine.
					heard = "waits for your a2p2 confirm"
				}
				fmt.Fprintf(out, "  %-16s %s  %s  %s\n", node.EscapeDisplay(p.Name), machineShown(p.Node, p.IDShared), escapeAll(p.Addrs, ","), heard)
				if h := heldText(p.Held); h != "" {
					fmt.Fprintln(out, "    "+h)
				}
			}
		}
	})
}

// maxStatusAgents caps the local agents shown in the text form of status
// so busy machines do not flood terminal or agent context; --json lists all.
const maxStatusAgents = 15

// quietSince says whether a machine last heard at lastHeard (RFC 3339) has
// been quiet for longer than node.QuietAfter: an hour without a word from a
// member that is up means asleep, offline or unreachable.
func quietSince(lastHeard string) bool {
	at, err := time.Parse(time.RFC3339, lastHeard)
	return err == nil && time.Since(at) > node.QuietAfter
}
