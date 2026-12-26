// What waits for the person: questions, requests and room problems, each with
// the next step, as doctor lists them: a short line each, or with --json all.
package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

const (
	waitingShown = 5  // by doctor's checks; --wait and --json list all
	waitingText  = 80 // characters of the first line of a question or request
	listWaiting  = "a2p2 doctor --wait 0"
)

// alertChecks asks the daemon what waits, holding the call for waitMS while
// there is nothing, and returns the lines and how many things wait. With the
// status of doctor's checks, only the newest get a line.
func alertChecks(c *cmd, waitMS int64, st *localapi.Status) ([]harness.Check, int, error) {
	cl, err := c.client()
	if err != nil {
		return nil, 0, err
	}
	var res localapi.AlertsResp
	if err := cl.Call(c.ctx, "alerts", localapi.WaitReq{WaitMS: waitMS}, &res); err != nil {
		return nil, 0, err
	}
	if st != nil { // the checks "network" and "database" say it
		res.Alerts = slices.DeleteFunc(res.Alerts, func(a localapi.Alert) bool { return a.Kind == node.AlertStorage || listenerAlert(a) })
	}
	n, more := len(res.Alerts), 0
	var rooms map[string]string
	if !*c.json && n > 0 {
		if st != nil && n > waitingShown {
			slices.SortStableFunc(res.Alerts, newerFirst)
			res.Alerts, more = res.Alerts[:waitingShown], n-waitingShown
		}
		if st == nil {
			st = &localapi.Status{} // if the call fails, rooms are shown by id
			_ = cl.Call(c.ctx, "status", localapi.StatusReq{}, st)
		}
		rooms = roomNames(*st)
	}
	out := make([]harness.Check, 0, len(res.Alerts)+1)
	for _, a := range res.Alerts {
		out = append(out, alertCheck(a, cmp.Or(rooms[a.Room], a.Room), *c.json))
	}
	if more > 0 {
		out = append(out, harness.Check{Name: "waiting: more", OK: true,
			Info: fmt.Sprintf("warning: %d more; list all with %s", more, listWaiting)})
	}
	return out, n, nil
}

func listenerAlert(a localapi.Alert) bool {
	return a.Kind == node.AlertNetwork && a.ID == "" && a.Node == ""
}

// newerFirst puts what has no time first: it is the state of things now.
func newerFirst(a, b localapi.Alert) int {
	switch {
	case a.Since == b.Since:
		return 0
	case a.Since == "":
		return -1
	case b.Since == "":
		return 1
	}
	return strings.Compare(b.Since, a.Since)
}

// roomNames is each room's label, as a command takes it for --room.
func roomNames(st localapi.Status) map[string]string {
	labels, held := map[string]string{}, map[string]int{}
	for _, r := range st.Rooms {
		labels[r.ID] = r.Label
	}
	for _, q := range st.Quarantined {
		labels[q.ID] = q.Label
	}
	for _, l := range labels {
		held[l]++
	}
	for id, l := range labels {
		if held[l] > 1 {
			tag := strings.TrimPrefix(id, "r_")
			labels[id] = l + "#" + tag[:min(len(tag), 8)]
		}
	}
	if st.Local != "" {
		labels[st.Local] = node.LocalLabel
	}
	return labels
}

// alertCheck is one waiting thing in the room of that name. With full it holds
// every id and all of the text, for --json.
func alertCheck(a localapi.Alert, room string, full bool) harness.Check {
	ch := harness.Check{Name: "waiting: " + a.Kind, OK: true}
	text, id := a.Text, a.ID
	switch a.Kind {
	case node.AlertRequest:
		if !full {
			id = a.ID[:min(len(a.ID), len("q_")+node.ShortIDLen)]
		}
		ch.Fix = "review with a2p2 confirm " + id
	case node.AlertQuestion:
		if !full {
			id = a.ID[:min(len(a.ID), node.ShortIDLen)]
		}
		ch.Fix = "answer with a2p2 reply " + id + " TEXT, or put it away with a2p2 ack " + id
	case node.AlertNetwork:
		text = display.EscapeDisplay(a.Text)
		switch {
		case a.Node != "":
			ch.Fix = "a2p2 status shows each machine's transport; a2p2 net check tries them now"
		case a.ID != "":
			ch.Fix = "if you did not take this decision, run a2p2 net on --outbound-only (or a2p2 net off) at a terminal"
		default:
			ch.Fix = networkFix(a.Text)
		}
	case node.AlertPermission:
		ch.Fix = "a2p2 allow list shows it and marks it as read. To end it: a2p2 allow stop " + a.ID
	case node.AlertRemoved, node.AlertFork, node.AlertClock: // the daemon has escaped the names in it
	default:
		text = display.EscapeDisplay(a.Text)
	}
	asked := a.Kind == node.AlertQuestion || a.Kind == node.AlertRequest || a.Kind == node.AlertPermission
	switch {
	case full:
		if a.Kind == node.AlertQuestion || a.Kind == node.AlertFork || a.Kind == node.AlertMissing {
			text = fmt.Sprintf("%s in room %s: %s", a.ID, a.Room, text)
		}
	case asked:
		who, said, ok := strings.Cut(text, " asks: ")
		if !ok || a.Kind != node.AlertQuestion {
			who, said = "", strings.ReplaceAll(text, " ("+a.Room+")", "")
		} else {
			who += " asks: "
		}
		text = who + firstLine(said)
		if a.Kind != node.AlertPermission {
			text = id + " " + text
		}
		if room != "" {
			text = room + " " + text
		}
	case room != "":
		text = room + ": " + text
	}
	ch.Info = "warning: " + text
	return ch
}

// firstLine is the start of a text, cut to one line's worth; a cut inside an
// isolated name closes it.
func firstLine(s string) string {
	s, rest, _ := strings.Cut(strings.TrimSpace(s), "\n")
	cut := localapi.Clip(s, waitingText)
	if cut == s && rest != "" {
		cut += "..."
	}
	if n := strings.Count(cut, "\u2068") - strings.Count(cut, "\u2069"); n > 0 {
		cut += strings.Repeat("\u2069", n)
	}
	return cut
}
