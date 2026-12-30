package main

import (
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

const maxStatusAgents = 15

// shortStatus is status --json without --all.
type shortStatus struct {
	localapi.Status
	AgentsOmitted int `json:"agents_omitted,omitempty"`
	QuietRooms    int `json:"quiet_rooms,omitempty"`
}

// shorten keeps what node.ShortList keeps, active and nearly full rooms with
// their levels, and of each room's writers the active ones.
func shorten(st localapi.Status, now time.Time) shortStatus {
	var others int
	st.Agents, st.Levels, others = node.ShortList(st.Agents, st.Levels, now)
	shown := map[string]node.Listener{}
	for _, a := range st.Agents {
		if l, ok := st.Listeners[a.ID]; ok {
			shown[a.ID] = l
		}
	}
	st.Listeners = shown
	for i := range st.Rooms {
		st.Rooms[i].Agents = slices.DeleteFunc(st.Rooms[i].Agents, func(w localapi.Writer) bool { return w.Inactive })
	}
	quiet := map[string]bool{}
	st.Rooms = slices.DeleteFunc(st.Rooms, func(r localapi.Room) bool {
		quiet[r.ID] = r.Quiet && !roomNearBudget(r)
		return quiet[r.ID]
	})
	st.Levels = slices.DeleteFunc(st.Levels, func(l store.AgentLevel) bool { return quiet[l.Room] })
	return shortStatus{Status: st, AgentsOmitted: others, QuietRooms: len(quiet) - len(st.Rooms)}
}

// printAgents writes the agents of this machine: the active ones up to
// maxStatusAgents, or all of them.
func printAgents(out io.Writer, st localapi.Status, all bool) {
	fmt.Fprintln(out, "agents on this machine")
	if len(st.Agents) == 0 {
		fmt.Fprintln(out, "  none registered")
	}
	now := time.Now()
	active, inactive := node.ActiveAgents(st.Agents, now, len(st.Agents))
	agents, _ := node.ActiveAgents(st.Agents, now, maxStatusAgents)
	if all {
		agents = st.Agents
	}
	for _, a := range agents {
		// One time: the latest it was heard from.
		when := "seen " + a.LastSeen.Local().Format("Jan 02 15:04") + " (no calls)"
		if last := a.LastActive; !last.IsZero() {
			if a.LastSeen.After(last) {
				last = a.LastSeen
			}
			when = "active " + last.Local().Format("Jan 02 15:04")
		}
		if l, ok := st.Listeners[a.ID]; ok {
			when += ", listener " + l.Text()
		} else if a.Listening {
			when += ", listening"
		}
		fmt.Fprintf(out, "  %-32s %-8s %s\n", a.ID, a.Harness, when)
	}
	if omitted := len(st.Agents) - len(agents); omitted > 0 {
		switch {
		case len(agents) == len(active):
			fmt.Fprintf(out, "  and %d %s (a2p2 status --all lists all)\n", omitted, localapi.NotActiveText)
		case inactive > 0:
			fmt.Fprintf(out, "  and %d more (%d %s; a2p2 status --all lists all)\n", omitted, inactive, localapi.NotActiveText)
		default:
			fmt.Fprintf(out, "  and %d more (a2p2 status --all lists all)\n", omitted)
		}
	}
	if st.ListenersSince != "" && len(agents) > 0 {
		fmt.Fprintln(out, "  listeners are known since the daemon started "+clock(st.ListenersSince))
	}
}

// joiningLines says which joins still wait, how to give one up, and which
// failed. A join labelled like a room held here is named by its id: leave takes
// that room first.
func joiningLines(st localapi.Status) (lines []string) {
	js := st.Joining
	held := func(name string) bool {
		return slices.ContainsFunc(st.Rooms, func(r localapi.Room) bool { return r.Label == name }) ||
			slices.ContainsFunc(st.Quarantined, func(q localapi.Quarantined) bool { return q.Label == name })
	}
	for _, j := range js {
		name := j.RoomLabel
		if name == "" || display.EscapeDisplay(name) != name || held(name) ||
			slices.ContainsFunc(js, func(o localapi.Joining) bool { return o.Room != j.Room && o.RoomLabel == name }) {
			name = j.Room
		}
		shown := display.EscapeDisplay(name)
		if j.Failed != "" {
			lines = append(lines, "could not join "+shown+": "+display.EscapeDisplay(j.Failed))
			continue
		}
		how := "waiting to join " + shown + ", since " + clock(j.Since)
		if j.NotSent != "" {
			how = "not joining " + shown + " yet: " + display.EscapeDisplay(j.NotSent)
		}
		lines = append(lines, how+"; cancel: "+shellLine([]string{"a2p2", "room", "leave", name}))
	}
	return lines
}
