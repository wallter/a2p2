package main

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// sessionsCmd lists the agent sessions open on this computer.
func sessionsCmd(c *cmd, args []string) error {
	if err := c.fs.Parse(permute(c.fs, args)); err != nil || c.fs.NArg() > 0 {
		return usagef("a2p2 sessions: takes no arguments")
	}
	var found node.LiveSessions
	return c.call("sessions", localapi.Empty{}, &found, func(out io.Writer) { printSessions(out, found, time.Now()) })
}

func printSessions(out io.Writer, found node.LiveSessions, now time.Time) {
	if len(found.Sessions) == 0 {
		fmt.Fprintln(out, "no open session that a2p2 can see")
	}
	for _, s := range found.Sessions {
		about := []string{}
		add := func(before, text string) {
			if text != "" {
				about = append(about, before+display.EscapeDisplay(text))
			}
		}
		add("", s.Doing)
		add("in ", s.Folder)
		add("", s.Model)
		if !s.Started.IsZero() {
			about = append(about, "started "+display.Age(now.Sub(s.Started))+" ago")
		}
		if s.CanWrite {
			add("write to ", s.Agent)
		} else {
			add("cannot be written to: ", s.WhyNot)
		}
		name := s.Name
		if name == "" {
			name = "no name"
		}
		fmt.Fprintf(out, "%-8s  %-19s  %s (%s)\n", display.EscapeDisplay(s.Harness), display.EscapeDisplay(string(s.State)), display.EscapeDisplay(name), strings.Join(about, ", "))
	}
	for _, n := range found.Notes {
		fmt.Fprintf(out, "%s: %s\n", display.EscapeDisplay(n.Harness), display.EscapeDisplay(n.Text))
	}
}
