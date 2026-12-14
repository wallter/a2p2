package main

// a2p2 status: this machine's rooms, agents, peers and network; --fingerprint prints its full node id alone.

import (
	"fmt"
	"os"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// statusCmd is a2p2 status; --fingerprint prints this machine's full node
// id alone, in groups of four as confirm shows a joiner's, so a person can
// send it to the other admin.
func statusCmd(c *cmd, args []string) error {
	fp := c.fs.Bool("fingerprint", false, "print only this machine's full fingerprint, to send to the other admin")
	if err := c.fs.Parse(permute(c.fs, args)); err != nil || c.fs.NArg() > 0 {
		return usagef("a2p2 status takes no arguments, only --fingerprint and --json; it lists rooms, agent IDs and network settings")
	}
	if !*fp {
		return status(c)
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	var st localapi.Status
	if err := cl.Call(c.ctx, "status", localapi.StatusReq{}, &st); err != nil {
		return err
	}
	if *c.json { // just the node and its fingerprint, never the rest of status
		return writeJSON(os.Stdout, map[string]string{"node": st.Node, "fingerprint": node.Fingerprint(st.Node)})
	}
	_, err = fmt.Fprintln(os.Stdout, node.Fingerprint(st.Node))
	return err
}

func status(c *cmd) error {
	var st localapi.Status
	return c.call("status", localapi.StatusReq{}, &st, func() {
		fmt.Printf("machine  %s (%s)  a2p2 %s  pid %d\n", node.EscapeDisplay(st.Name), machineShown(st.Node, st.IDShared), st.Version, st.PID)
		if _, line := daemonVersionNote(st.Version, version); line != "" {
			fmt.Println("         " + line)
		}
		printNetwork(os.Stdout, st)
		if st.Waiting > 0 {
			fmt.Printf("requests %d pending. Run a2p2 confirm to review.\n", st.Waiting)
		}
		if len(st.Permissions) > 0 {
			fmt.Println("allowed  while you were away (a2p2 allow dismiss marks it as read, a2p2 allow stop ends it)")
			printPermissions(st.Permissions)
		}
		fmt.Printf("files    %s held of %s on this machine\n", sizeText(st.Files.Held), sizeText(st.Files.Budget))
		if st.Files.Unknown > 0 {
			fmt.Printf("         %d unknown files (%s) under blobs/ in the state directory, left alone: a2p2 did not write them\n", st.Files.Unknown, sizeText(st.Files.UnknownBytes))
		}
		if st.UIFault != "" {
			fmt.Println("ui       off: " + node.EscapeDisplay(st.UIFault))
		} else {
			fmt.Println("ui       run a2p2 ui to open the local page")
		}
		if u := st.Unattended; u != nil {
			fmt.Println("person   " + personUseText(*u))
		}
		for _, w := range homeWarnings(c.home) {
			fmt.Println("WARNING  " + node.EscapeDisplay(w))
		}
		for _, w := range daemon.ConfigWarnings(c.home) {
			fmt.Println("WARNING  " + node.EscapeDisplay(w))
		}
		fmt.Println("rooms")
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
			fmt.Printf("  %-20s machines: %d%s\n", name, len(r.Members), files)
			if r.MayBeRemoved {
				fmt.Println("    " + node.MaybeRemovedText)
			}
			if r.RecordForks > 0 {
				fmt.Println("    " + node.RecordForkText(r.RecordForks))
			}
		}
		for _, q := range st.Quarantined {
			fmt.Printf("  %-20s %s\n", node.EscapeDisplay(q.Label)+" ("+q.ID+")", node.QuarantineText)
			fmt.Println("    why: " + node.EscapeDisplay(q.Reason))
			fmt.Println("    fix: " + node.QuarantineFix(q.ID, q.ID == st.Local))
		}
		fmt.Println("agents on this machine")
		if len(st.Agents) == 0 {
			fmt.Println("  none registered")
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
			fmt.Printf("  %-32s %-8s %s\n", a.ID, a.Harness, when)
		}
		if omitted := len(st.Agents) - len(agents); omitted > 0 {
			days := int(node.AgentRecentFor / (24 * time.Hour))
			switch {
			case len(allRecent) <= maxStatusAgents:
				fmt.Printf("  and %d not seen for %d days (a2p2 status --json lists them)\n", omitted, days)
			case old > 0:
				fmt.Printf("  and %d more (%d not seen for %d days; a2p2 status --json lists all)\n", omitted, old, days)
			default:
				fmt.Printf("  and %d more (a2p2 status --json lists all)\n", omitted)
			}
		}
		if len(st.Peers) > 0 {
			fmt.Println("other machines")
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
				fmt.Printf("  %-16s %s  %s  %s\n", node.EscapeDisplay(p.Name), machineShown(p.Node, p.IDShared), escapeAll(p.Addrs, ","), heard)
				if h := heldText(p.Held); h != "" {
					fmt.Println("    " + h)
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
