package main

// a2p2 alerts: the alerts of this machine, or one that arrives, each shown with the command that deals with it.

import (
	"fmt"
	"io"
	"strings"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func alerts(c *cmd, args []string) error {
	wait := c.fs.Int("wait", 0, "wait up to this many seconds (at most 120) for something")
	if err := c.fs.Parse(permute(c.fs, args)); err != nil {
		return errUsage
	}
	if c.fs.NArg() > 0 {
		return usagef("a2p2 alerts [--wait SECONDS]: takes no arguments")
	}
	waitMS, err := waitSeconds(*wait)
	if err != nil {
		return err
	}
	var res localapi.AlertsResp
	return c.call("alerts", localapi.WaitReq{WaitMS: waitMS}, &res, func(out io.Writer) {
		if len(res.Alerts) == 0 {
			fmt.Fprintln(out, "No alerts.")
		}
		for _, a := range res.Alerts {
			printAlert(out, a)
		}
	})
}

// printAlert shows one alert with the command that deals with it. The
// daemon has escaped what other machines wrote in its text; a request's
// text is shown as confirm shows it (approvalText), and the lines of a
// question's body after its first are indented deeper than the asker's
// line, so a body cannot draw a line that reads as another asker with a
// mark (D65).
func printAlert(w io.Writer, a localapi.Alert) {
	switch a.Kind {
	case node.AlertRequest:
		fmt.Fprintf(w, "Request %s\n  %s\n  Review with a2p2 confirm %s\n", a.ID, approvalText(a.Text, "    "), a.ID)
	case node.AlertQuestion:
		fmt.Fprintf(w, "Question %s in room %s\n  %s\n  Answer with a2p2 send --room %s --reply-to %s TEXT\n",
			a.ID, a.Room, strings.ReplaceAll(a.Text, "\n", "\n    "), a.Room, a.ID)
	case node.AlertNetwork:
		// The text can quote peers' names and errors: escaped as one line.
		switch {
		case a.Node != "":
			fmt.Fprintf(w, "Networking\n  %s\n  a2p2 status shows each machine's transport; a2p2 net check tries them now\n", node.EscapeDisplay(a.Text))
		case a.ID != "":
			fmt.Fprintf(w, "Networking\n  %s\n  If you did not take this decision, run a2p2 net on --outbound-only (or a2p2 net off) at a terminal\n", node.EscapeDisplay(a.Text))
		default:
			fmt.Fprintf(w, "Networking\n  %s\n  Choose another address with a2p2 net on ADDR, or run a2p2 net off\n", a.Text)
		}
	case node.AlertPermission:
		fmt.Fprintf(w, "Setup permission %s\n  %s\n  Mark it as read with a2p2 allow dismiss %s\n", a.ID, approvalText(a.Text, "    "), a.ID)
	case node.AlertRemoved:
		fmt.Fprintf(w, "Room %s\n  %s\n", a.Room, approvalText(a.Text, "    "))
	default:
		fmt.Fprintf(w, "%s %s in room %s\n  %s\n", a.Kind, a.ID, a.Room, a.Text)
	}
}
