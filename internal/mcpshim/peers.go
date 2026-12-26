package mcpshim

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func sharedOf(st localapi.Status) map[string]bool {
	out := map[string]bool{}
	if st.IDShared {
		out[st.Node] = true
	}
	for _, r := range st.Rooms {
		for _, m := range r.Members {
			if m.IDShared {
				out[m.Node] = true
			}
		}
	}
	for _, p := range st.Peers {
		if p.IDShared {
			out[p.Node] = true
		}
	}
	return out
}

func localID(id string, st localapi.Status) string {
	if l, _, ok := strings.Cut(id, "@"); ok && st.IDShared && core.ValidNode(st.Node) {
		return l + "@" + st.Node
	}
	return id
}

type peersIn struct {
	LocalAgent *string `json:"local_agent,omitempty" jsonschema:"exact label, including older registrations"`
}

type peerAgent struct {
	Agent    string `json:"agent"`
	Harness  string `json:"harness"`
	LastSeen string `json:"last_seen,omitempty"`

	LastActive string `json:"last_active,omitempty"`

	Listening bool `json:"listening,omitempty"`
	Inactive  bool `json:"inactive,omitempty"`
}

func describeAgent(a store.Agent, st localapi.Status) peerAgent {
	out := peerAgent{Agent: localID(a.ID, st), Harness: clip(a.Harness, 64), Listening: a.Listening}
	if !a.LastActive.IsZero() {
		out.LastActive = a.LastActive.UTC().Format(time.RFC3339)
	}
	return out
}

func (sh *shim) peers(ctx context.Context, in peersIn) (string, error) {
	var label string
	if in.LocalAgent != nil {
		label = *in.LocalAgent
		if !core.ValidLabel(label) {
			return "", inputError("local_agent takes an exact label without @machine")
		}
	}
	id, err := sh.agent(ctx, false)
	if err != nil {
		return "", err
	}

	var st localapi.Status
	err = sh.c.Call(ctx, "status", localapi.StatusReq{Agent: id, LocalAgent: label, PeersOnly: label == ""}, &st)
	if err != nil {
		return "", err
	}
	if label != "" {

		local := []peerAgent{}
		for _, a := range st.Agents {
			if a.Label == label {
				match := describeAgent(a, st)
				last := a.LastSeen
				if a.LastActive.After(last) {
					last = a.LastActive
				}
				match.Inactive = !node.IsPerson(a.Label) && !node.AgentActive(last, a.Listening, time.Now())
				if !a.LastSeen.IsZero() {
					match.LastSeen = a.LastSeen.UTC().Format(time.RFC3339)
				}
				local = append(local, match)
				break
			}
		}
		return jsonOut(map[string]any{"local_agents": local})
	}
	names, shown := machineNames(st), shownLabels(st)
	type writer struct {
		Agent    string `json:"agent"`
		LastSeen string `json:"last_seen"`
	}
	// A machine is named once, in other_machines: rooms give ids.
	type room struct {
		roomRef
		Machines      []string `json:"machines"`
		Admins        []string `json:"admins,omitempty"`
		Omitted       int      `json:"machines_omitted,omitempty"`
		Agents        []writer `json:"agents_seen_writing"`
		AgentsOmitted int      `json:"agents_seen_writing_omitted,omitempty"`
		Pending       int      `json:"changes_waiting_for_approval,omitempty"`
	}
	now := time.Now()
	rooms, quietRooms := []room{}, 0
	// The writers of other machines left out as not active, each once, unless
	// another room lists them.
	quiet, listed := map[string]bool{}, map[string]bool{}
	var capped, unheard bool
	for _, r := range st.Rooms {
		if r.ID == st.Local { // its agents are local_agents
			continue
		}
		x := room{roomRef: ref(shown[r.ID]), Machines: []string{}, Agents: []writer{}, Pending: r.Waiting + len(r.Pending)}
		others := map[string]bool{} // members elsewhere with no message here
		for i, m := range r.Members {
			id := machineID(m.Node, m.IDShared)
			if m.Node != st.Node {
				others["@"+id] = true
			}
			if i >= maxListed {
				x.Omitted = len(r.Members) - i
				break
			}
			x.Machines = append(x.Machines, id)
			if m.Admin {
				x.Admins = append(x.Admins, id)
			}
		}
		for _, w := range r.Agents {
			_, at, _ := strings.Cut(w.Agent, "@")
			delete(others, "@"+at)
			switch {
			case strings.HasPrefix(st.Node, at): // in local_agents
			case w.Inactive:
				quiet[w.Agent] = true
			case len(x.Agents) >= maxListed:
				capped = true
				x.AgentsOmitted++
			default:
				listed[w.Agent] = true
				x.Agents = append(x.Agents, writer{line(w.Agent, 0), w.LastSeen})
			}
		}
		if r.Quiet {
			quietRooms++
			continue
		}
		unheard = unheard || len(others) > 0
		rooms = append(rooms, x)
	}
	agents, omitted := node.ActiveAgents(st.Agents, now, maxLocalAgents)
	omitted += st.AgentsOmitted
	// The list's limit cut an agent here, or the daemon cut some before it and
	// every one it kept is active, so one it left out may be active too.
	active, _ := node.ActiveAgents(st.Agents, now, len(st.Agents))
	eligible := len(active)
	for _, a := range active {
		if node.IsPerson(a.Label) {
			eligible--
		}
	}
	capped = capped || eligible > maxLocalAgents || st.AgentsOmitted > 0 && eligible >= maxLocalAgents
	local := make([]peerAgent, 0, len(agents))
	for _, a := range agents {
		local = append(local, describeAgent(a, st))
	}
	type peer struct {
		Machine string `json:"machine"`
		Name    string `json:"machine_name"`
		State   string `json:"state"`
	}
	others := []peer{}
	for i, p := range st.Peers {
		if i >= 100 {
			break
		}
		state := "not heard from in this run"
		if st.Network.State == "off" {
			state = "not contacted: networking is off on this machine"
		} else if p.LastHeard != "" {
			state = "last heard " + p.LastHeard
		}
		if p.OtherVersion {
			state = node.OtherVersionText(p.Name)
		}
		others = append(others, peer{machineID(p.Node, p.IDShared), machineName(p.Node, p.Name, names, p.IDShared), state})
	}
	out := map[string]any{"machine": machineID(st.Node, st.IDShared), "machine_name": machineName(st.Node, st.Name, names, st.IDShared), "rooms": rooms,
		"local_agents": local, "other_machines": others}
	if omitted > 0 {
		out["local_agents_omitted"] = omitted
	}
	if quietRooms > 0 {
		out["quiet_rooms"] = quietRooms
	}
	for agent := range listed {
		delete(quiet, agent)
	}
	var notes []string
	if unheard {
		notes = append(notes, "An agent of another machine shows here once it has written in the room.")
	}
	if note := rosterNote(omitted+len(quiet), capped); note != "" {
		notes = append(notes, note)
	}
	if len(notes) > 0 {
		out["note"] = strings.Join(notes, " ")
	}
	return jsonOut(out)
}

// rosterNote says how many agents the lists leave out and how to see them.
func rosterNote(omitted int, capped bool) string {
	if omitted == 0 {
		return ""
	}
	why := localapi.NotActiveText
	if capped {
		why += ", or past the list's limit"
	}
	return fmt.Sprintf("%d agents %s are left out; a send to one works as before. peers {\"local_agent\":LABEL} shows one of this machine.", omitted, why)
}
