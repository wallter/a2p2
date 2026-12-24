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
	type machine struct {
		Machine  string `json:"machine"`
		Name     string `json:"machine_name"`
		Admin    bool   `json:"admin,omitempty"`
		Here     bool   `json:"this_machine,omitempty"`
		IDShared bool   `json:"id_shared,omitempty"`
	}
	names, shown := machineNames(st), shownLabels(st)
	type writer struct {
		Agent     string `json:"agent"`
		LastSeen  string `json:"last_seen"`
		Listening bool   `json:"listening,omitempty"`
	}
	type room struct {
		roomRef
		Machines      []machine `json:"machines"`
		Omitted       int       `json:"machines_omitted,omitempty"`
		Agents        []writer  `json:"agents_seen_writing"`
		AgentsOmitted int       `json:"agents_seen_writing_omitted,omitempty"`
		Pending       int       `json:"changes_waiting_for_approval,omitempty"`
	}
	now := time.Now()
	rooms, quietRooms := []room{}, 0
	// The writers of other machines left out as not active, each once, unless
	// another room lists them.
	quiet, listed := map[string]bool{}, map[string]bool{}
	var capped bool
	for _, r := range st.Rooms {
		x := room{roomRef: ref(r.ID, shown[r.ID], st.Local), Machines: []machine{}, Agents: []writer{},
			Pending: r.Waiting + len(r.Pending)}
		for i, m := range r.Members {
			if i >= maxListed {
				x.Omitted = len(r.Members) - i
				break
			}
			x.Machines = append(x.Machines, machine{machineID(m.Node, m.IDShared), machineName(m.Node, m.Name, names, m.IDShared),
				m.Admin, m.Node == st.Node, m.IDShared})
		}

		limit := maxListed
		if r.ID == st.Local {
			limit = maxLocalAgents
		}
		for _, w := range r.Agents {
			switch {
			case w.Inactive:
				// Those of this machine are counted with local_agents.
				if _, at, _ := strings.Cut(w.Agent, "@"); !strings.HasPrefix(st.Node, at) {
					quiet[w.Agent] = true
				}
			case len(x.Agents) >= limit:
				capped = true
			default:
				listed[w.Agent] = true
				x.Agents = append(x.Agents, writer{line(w.Agent, 0), w.LastSeen, w.Listening})
			}
		}
		x.AgentsOmitted = len(r.Agents) - len(x.Agents)
		if r.Quiet {
			quietRooms++
			continue
		}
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
		Machine  string `json:"machine"`
		Name     string `json:"machine_name"`
		State    string `json:"state"`
		IDShared bool   `json:"id_shared,omitempty"`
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
		others = append(others, peer{machineID(p.Node, p.IDShared), machineName(p.Node, p.Name, names, p.IDShared), state, p.IDShared})
	}
	out := map[string]any{"machine": machineID(st.Node, st.IDShared), "machine_name": machineName(st.Node, st.Name, names, st.IDShared), "rooms": rooms,
		"local_agents": local, "local_agents_omitted": omitted, "other_machines": others}
	if quietRooms > 0 {
		out["quiet_rooms"] = quietRooms
	}
	for agent := range listed {
		delete(quiet, agent)
	}
	if note := rosterNote(omitted+len(quiet), capped); note != "" {
		out["note"] = note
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
	return fmt.Sprintf("%d agents %s are left out; a send to one works as before. a2p2 status --all --json lists all.", omitted, why)
}
