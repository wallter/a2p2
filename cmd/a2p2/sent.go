package main

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// printSent prints what became of a send or reply: the id alone, or the
// request that waits, on out, and all it has to say about it on stderr.
func (c *cmd) printSent(out io.Writer, req localapi.SendReq, m localapi.SendResp) {
	switch m.State {
	case node.RequestDeclined:
		fmt.Fprintf(out, "request %s declined: nothing was sent\n", m.Request)
		return
	case node.RequestWaiting:
		fmt.Fprintf(out, "request %s %s: a person must confirm on this machine; nothing is sent until then\n", m.Request, m.State)
		fmt.Fprintf(out, "Review it with: a2p2 confirm %s\n", m.Request)
	default:
		fmt.Fprintln(out, node.ShortID(m.Message))
	}
	say := func(line string) { fmt.Fprintln(c.stderr(), line) }
	if m.Already {
		say("already sent")
		return
	}
	if req.Replaces != "" {
		if m.State == node.RequestSent {
			say(amendedText(req.Replaces, req.Text))
		}
		return
	}
	if len(req.Choices) > 0 && toThePerson(req.To) {
		say("the person answers in a2p2 ui, or in their own terminal (not an agent's shell): a2p2 send --reply-to " + node.ShortID(m.Message) + " <choice>")
	}
	if where := sentTo(req, m); where != "" {
		say(where)
	}
	for _, n := range m.Notes {
		say(display.EscapeDisplay(n))
	}
}

// sentTo names what the command left open: the agents it did not give with
// their machine, and the room.
func sentTo(req localapi.SendReq, m localapi.SendResp) string {
	var parts []string
	given := slices.DeleteFunc(slices.Clone(req.To), func(v string) bool { return !strings.Contains(v, "@") })
	if len(m.To) > len(given) || len(given) < len(req.To) && len(m.To) > 0 {
		parts = append(parts, "to "+escapeAll(m.To, ", "))
	}
	if req.Room == "" && req.ReplyTo == "" && m.RoomLabel != "" && m.RoomLabel != node.LocalLabel {
		parts = append(parts, "in room "+display.EscapeDisplay(m.RoomLabel))
	}
	return strings.Join(parts, " ")
}

func toThePerson(to []string) bool {
	if len(to) == 0 {
		return true
	}
	return slices.ContainsFunc(to, func(v string) bool {
		l, _, _ := strings.Cut(v, "@")
		return v == node.Everyone || node.IsPerson(l)
	})
}

func amendedText(replaces, text string) string {
	if strings.TrimSpace(text) == "" {
		return "withdrew " + display.EscapeDisplay(replaces)
	}
	return "replaced the text of " + display.EscapeDisplay(replaces)
}
