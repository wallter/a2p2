// What waits for the person: questions, requests and room problems, each with
// the next step, as doctor lists them.
package main

import (
	"fmt"
	"strings"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// quoted starts every further line of a text, so that none of it can pass for
// a line of doctor's own.
const quoted = "      | "

// alertChecks asks the daemon what waits, holding the call for waitMS while
// there is nothing.
func alertChecks(c *cmd, waitMS int64) ([]harness.Check, error) {
	cl, err := c.client()
	if err != nil {
		return nil, err
	}
	var res localapi.AlertsResp
	if err := cl.Call(c.ctx, "alerts", localapi.WaitReq{WaitMS: waitMS}, &res); err != nil {
		return nil, err
	}
	out := make([]harness.Check, 0, len(res.Alerts))
	for _, a := range res.Alerts {
		out = append(out, alertCheck(a))
	}
	return out, nil
}

func alertCheck(a localapi.Alert) harness.Check {
	ch := harness.Check{Name: "waiting: " + a.Kind, OK: true}
	switch a.Kind {
	case node.AlertRequest:
		ch.Info, ch.Fix = approvalText(a.Text, quoted), "review with a2p2 confirm "+a.ID
	case node.AlertQuestion:
		ch.Info = fmt.Sprintf("%s in room %s: %s", a.ID, a.Room, strings.ReplaceAll(a.Text, "\n", "\n"+quoted))
		ch.Fix = fmt.Sprintf("answer with a2p2 send --room %s --reply-to %s TEXT", a.Room, a.ID)
	case node.AlertNetwork:
		ch.Info = display.EscapeDisplay(a.Text)
		switch {
		case a.Node != "":
			ch.Fix = "a2p2 status shows each machine's transport; a2p2 net check tries them now"
		case a.ID != "":
			ch.Fix = "if you did not take this decision, run a2p2 net on --outbound-only (or a2p2 net off) at a terminal"
		default:
			ch.Fix = "choose another address with a2p2 net on ADDR, or run a2p2 net off"
		}
	case node.AlertPermission:
		ch.Info, ch.Fix = approvalText(a.Text, quoted), "mark it as read with a2p2 allow dismiss "+a.ID
	case node.AlertRemoved:
		ch.Info = approvalText(a.Text, quoted)
	default:
		ch.Info = fmt.Sprintf("%s in room %s: %s", a.ID, a.Room, display.EscapeDisplay(a.Text))
	}
	ch.Info = "warning: " + strings.ReplaceAll(strings.ReplaceAll(ch.Info, "\n"+quoted, "\n"), "\n", "\n"+quoted)
	return ch
}
