package mcpshim

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// waitsForMail reports whether a wait can wake the harness's idle session.
func waitsForMail(harness string) bool {
	return harness == "claude" || harness == "agy" || harness == "codex" || harness == "hermes"
}

func wakeHint(harness, id string, st node.AgentIdentity) string {

	if st.Listening && st.Listener != nil && st.Listener.Kind == node.ListenHook && !st.AllRoomsAtNone() {
		return hookOpenHint
	}
	canWait := waitsForMail(harness)
	if canWait && st.Listening {
		if !st.HasMarkedWait() {
			return "Wait scope unknown. Another session may own it. Avoid duplicate waits. Check inbox between steps."
		}
		var outside, filtered, muted bool
		for _, r := range st.Rooms {
			outside = outside || r.Unread > 0 && r.Wait == ""
			filtered = filtered || r.UnreadWithFilteredWait()
			muted = muted || r.WaitAtNone()
		}
		if outside {
			if filtered {
				return "Some unread mail may fall outside the wait. Check --room, --from and --first. Avoid duplicate waits."
			}
			return "No open wait shown for a room with unread mail. Check --room. Avoid duplicate waits."
		}
		if filtered {
			return "A filtered wait may miss unread mail. Check --from and --first. Avoid duplicate waits across sessions."
		}
		if muted {
			return "Level none skips new mail. Check unread, then skipped. Avoid duplicate waits. Check inbox between steps."
		}
		return "Another session may own the wait. Avoid duplicate waits. Check inbox between steps."
	}
	if canWait && st.AllRoomsAtNone() {
		return `All rooms skip new messages (level none). Review any unread items first. For skipped messages use inbox {"skipped":true}.`
	}
	label, _, _ := strings.Cut(id, "@")
	cmd := "a2p2 wait --as " + label
	switch harness {
	case "claude", "agy":
		hint := "run `" + cmd + "` in the background. Exit 0 means call inbox. On 3, wait again."
		if harness == "agy" {
			return "If your shell reports completion, " + hint + " Otherwise call inbox between steps."
		}
		return "After reading, " + hint
	case "codex":
		return "If no watcher runs: `" + cmd + " --watch --notify-to ADAPTER` (" + codexRecipe + "). Else call inbox between steps."
	case "hermes":
		// The wait's output goes to /dev/null: it quotes mail, and Hermes puts a
		// finished command's output into a user turn.
		return "After reading, run `" + cmd + " >/dev/null` (terminal: background, notify_on_complete). Exit 0: call inbox; 3: wait again. One-shot run: call inbox between steps."
	case "opencode", "pi":
		return "No automatic wake. Call inbox between steps."
	}
	return ""
}

const codexRecipe = "github.com/wallter/a2p2/blob/main/docs/HARNESSES.md#codex-wake"

const hookWakeHint = "Addressed mail wakes this session when it is idle. Start no `a2p2 wait`, unless this session skips permission prompts."

// hookOpenHint is for a hook known only by the label: sessions may share one.
const hookOpenHint = "A wake hook waits for this agent's mail, maybe for another session. Start no `a2p2 wait`. Check inbox between steps."

type whoamiIn struct {
	Name string `json:"name,omitempty" jsonschema:"adopt once before reading if unpinned"`
}

func (sh *shim) rename(ctx context.Context, name string) error {
	name = strings.TrimSpace(name)
	clean := core.CleanLabel(name)
	if node.IsPerson(name) || node.IsPerson(clean) {
		return inputError("the label \"human\" is reserved for the person on this machine")
	}
	if !core.ValidLabel(name) || clean != name {
		return inputError("name must be a valid label (1-56 chars: letters, digits, . _ -; starting and ending with a letter or digit)")
	}
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if sh.pinned {
		return inputError("label is fixed by --name or A2P2_NAME for this session")
	}
	if sh.renamed {
		if name == sh.label {
			return nil
		}
		return inputError("label was already set for this session")
	}
	if sh.readMessages || sh.activeInbox > 0 {
		return inputError("cannot change label after reading messages in this session")
	}
	if err := personHarness(sh.harness); err != nil {
		return err
	}
	var a store.Agent
	if err := sh.c.Call(ctx, "register", localapi.RegisterReq{Harness: sh.harness, Label: name, Cwd: sh.cwd}, &a); err != nil {
		return err
	}
	sh.label = name
	sh.id = a.ID
	sh.renamed = true
	return nil
}

func (sh *shim) whoami(ctx context.Context, in whoamiIn) (string, error) {
	if in.Name != "" {
		if err := sh.rename(ctx, in.Name); err != nil {
			return "", err
		}
	}
	id, err := sh.agent(ctx, false)
	if err != nil {
		return "", err
	}
	st, err := sh.identity(ctx, id)
	var missing *localapi.Error
	if errors.As(err, &missing) && missing.Code == node.ErrorNotRegistered {

		id, err = sh.agent(ctx, true)
		if err != nil {
			return "", err
		}
		st, err = sh.identity(ctx, id)
	}
	if err != nil {
		return "", err
	}

	if st.Agent != "" {
		id = st.Agent
	}
	sh.selfMu.Lock()
	sh.local, sh.node = st.Local, st.Node
	sh.selfMu.Unlock()
	type room struct {
		roomRef
		Level  string `json:"level"`
		Unread *int   `json:"unread,omitempty"` // left out where level none counts nothing
		ToYou  int    `json:"to_you,omitempty"`
		Wait   string `json:"wait,omitempty"`
	}
	rooms := make([]room, 0, len(st.Rooms))
	action := "Use MCP inbox."
	var filteredLevels bool
	quiet := 0
	for _, r := range st.Rooms {
		if r.Quiet {
			quiet++
			continue
		}

		if r.Unread > 0 {
			action = "Call MCP inbox now. Return seen after review."
		}
		if r.Level != store.LevelAll {
			filteredLevels = true
		}
		unread := &r.Unread
		if r.Unread == 0 && r.SkipsNewMessages() {
			unread = nil
		}
		rooms = append(rooms, room{ref(r.ID, r.Label, st.Local), r.Level, unread, r.ToYou, r.Wait})
	}
	note := "Peer-supplied names. " + action + " Plain `a2p2 inbox` marks mail read."
	if filteredLevels {
		label, _, _ := strings.Cut(id, "@")
		note += ` Rooms at addressed show mail naming you, thread replies and @everyone; change with inbox {"level":"all"} or a2p2 level --as ` + label + ` --all-rooms all.`
	}
	out := map[string]any{
		"agent": id, "machine": machineID(st.Node, st.IDShared), "machine_name": line(st.Name, 64), "rooms": rooms, "human": st.Human,
		"note": note,
	}
	if quiet > 0 {
		out["quiet_rooms"] = quiet
	}
	if sh.version != "" && st.Version != "" && sh.version != st.Version {
		out["different_versions"] = map[string]string{"mcp": sh.version, "daemon": st.Version}
	}
	if st.IDShared {
		out["machine_id_shared"] = true
	}
	if st.Listening {
		out["listening"] = true
	}
	if l := st.Listener; l != nil && (l.State != node.ListenerUnknown || waitsForMail(sh.harness)) {
		out["listener"] = l.Text()
	}
	how := wakeHint(sh.harness, id, st.AgentIdentity)
	if sh.hookWakes != nil && sh.hookWakes() && !st.AllRoomsAtNone() && sh.hookFinds(ctx, id) {
		how = hookWakeHint
	}
	if how != "" {
		out["wake"] = how
	}
	return jsonOut(out)
}

// hookFinds asks the daemon as the session's hook does. In a folder of several
// agents a hook without a name waits for none of them (D203).
func (sh *shim) hookFinds(ctx context.Context, id string) bool {
	var u localapi.Unread
	err := sh.c.Call(ctx, "unread", localapi.UnreadReq{Harness: sh.harness, Label: os.Getenv("A2P2_NAME"), Cwd: sh.cwd}, &u)
	return err == nil && u.Agent == id
}

func (sh *shim) identity(ctx context.Context, id string) (localapi.IdentityResp, error) {
	var view localapi.IdentityResp
	err := sh.c.Call(ctx, "identity", localapi.IdentityReq{Agent: id}, &view)
	return view, err
}

const (
	maxLocalAgents = node.MaxPeerAgents
	maxListed      = 64
)

func machineID(n string, shared bool) string {
	if shared {
		return n
	}
	return core.ShortNode(n)
}

func machineName(n, name string, names map[string]map[string]bool, shared bool) string {
	if name == "" {
		return machineID(n, shared)
	}
	if len(names[display.LabelKey(name)]) > 1 {
		return line(name, 64) + "#" + machineID(n, shared)
	}
	return line(name, 64)
}

func shownLabels(st localapi.Status) map[string]string {
	stored := map[string]string{}
	for _, r := range st.Rooms {
		stored[r.ID] = r.Label
	}
	for _, q := range st.Quarantined {
		stored[q.ID] = q.Label
	}
	return node.ShownLabels(st.Local, stored)
}

func machineNames(st localapi.Status) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	shared := sharedOf(st)
	add := func(n, name string) {
		id := machineID(n, shared[n])
		for _, v := range []string{name, id} {
			if v == "" {
				continue
			}
			k := display.LabelKey(v)
			if out[k] == nil {
				out[k] = map[string]bool{}
			}
			out[k][n] = true
		}
	}
	add(st.Node, st.Name)
	for _, r := range st.Rooms {
		for _, m := range r.Members {
			add(m.Node, m.Name)
		}
	}
	for _, p := range st.Peers {
		add(p.Node, p.Name)
	}
	return out
}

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
	// The daemon's status does not know the caller's unread mail.
	unread := map[string]bool{}
	if view, err := sh.identity(ctx, id); err == nil {
		for _, r := range view.Rooms {
			unread[r.ID] = r.Unread > 0
		}
	}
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
		if r.Quiet && !unread[r.ID] {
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
