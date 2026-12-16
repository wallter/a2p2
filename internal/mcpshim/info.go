package mcpshim

// Read-only identity and discovery tools: whoami (with wake hint) and peers,
// plus machine/room naming helpers shared across results.

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// wakeHint describes the harness's wake path (D99, D118). A wait
// reports new mail but never confirms a read.
func wakeHint(harness, id string, st node.AgentIdentity) string {
	// A wait can belong to a different session with the same mailbox.
	// Even an unfiltered wait may not wake this session.
	canWait := harness == "claude" || harness == "agy" || harness == "codex"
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
		return "Check for a watcher first. Use `" + cmd + " --watch --notify-to /path/to/adapter` with an existing trusted adapter for this session. Otherwise call inbox between steps."
	case "opencode", "hermes", "pi":
		return "No automatic wake. Call inbox between steps."
	}
	return ""
}

type whoamiIn struct {
	Name string `json:"name,omitempty" jsonschema:"adopt once before reading if unpinned"`
}

// rename adopts name as this session's label via whoami(name) (D115).
// Guards: unpinned launcher, valid non-human label unchanged by CleanLabel,
// once per session (same-name retry is idempotent), and before any messages
// or files have been shown/fetched or while an inbox call is in flight.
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
			return nil // idempotent retry of the same label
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
		// A restored daemon may have lost the startup registration.
		id, err = sh.agent(ctx, true)
		if err != nil {
			return "", err
		}
		st, err = sh.identity(ctx, id)
	}
	if err != nil {
		return "", err
	}
	// A shared machine prefix can change the display ID mid-session.
	// Keep the registration ID for calls into the daemon.
	if st.Agent != "" {
		id = st.Agent
	}
	sh.selfMu.Lock()
	sh.local, sh.node = st.Local, st.Node
	sh.selfMu.Unlock()
	type room struct {
		roomRef
		Level  string `json:"level"`
		Unread int    `json:"unread"`
		Wait   string `json:"wait,omitempty"`
	}
	rooms := make([]room, 0, len(st.Rooms))
	action := "Use MCP inbox."
	for _, r := range st.Rooms {
		// A previous wait may have reported this mail without confirming a read.
		if r.Unread > 0 {
			action = "Call MCP inbox now. Return seen after review."
		}
		rooms = append(rooms, room{ref(r.ID, r.Label, st.Local), r.Level, r.Unread, r.Wait})
	}
	out := map[string]any{
		"agent": id, "machine": machineID(st.Node, st.IDShared), "machine_name": line(st.Name, 64), "rooms": rooms, "human": st.Human,
		"note": "Peer-supplied names. " + action + " Plain `a2p2 inbox` marks mail read.",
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
	if how := wakeHint(sh.harness, id, st.AgentIdentity); how != "" {
		out["wake"] = how
	}
	return jsonOut(out)
}

func (sh *shim) identity(ctx context.Context, id string) (localapi.IdentityResp, error) {
	var view localapi.IdentityResp
	err := sh.c.Call(ctx, "identity", localapi.IdentityReq{Agent: id}, &view)
	var e *localapi.Error
	if !errors.As(err, &e) || !e.Unknown {
		return view, err
	}

	// API v2 daemons before D121 expose the same information in three calls.
	var st localapi.Status
	if err := sh.c.Call(ctx, "status", nil, &st); err != nil {
		return localapi.IdentityResp{}, err
	}
	var ls localapi.LevelResp
	if err := sh.c.Call(ctx, "level", localapi.LevelReq{Agent: id}, &ls); err != nil {
		return localapi.IdentityResp{}, err
	}
	var u localapi.Unread
	if err := sh.c.Call(ctx, "unread", localapi.UnreadReq{Agent: id}, &u); err != nil {
		return localapi.IdentityResp{}, err
	}
	level := map[string]string{}
	for _, l := range ls.Levels {
		level[l.Room] = l.Level
	}
	unread := map[string]int{}
	for _, c := range u.Rooms {
		unread[c.Room] = c.Count
	}
	view.Version = st.Version
	// Full status lists registrations by their stored short IDs.
	view.AgentIdentity = node.AgentIdentity{Agent: localID(id, st), Node: st.Node, Name: st.Name, Human: st.Human, Local: st.Local, IDShared: st.IDShared}
	shown := shownLabels(st)
	for _, r := range st.Rooms {
		l := level[r.ID]
		if l == "" {
			l = store.LevelAll
		}
		view.Rooms = append(view.Rooms, node.IdentityRoom{ID: r.ID, Label: shown[r.ID], Level: l, Unread: unread[r.ID]})
	}
	for _, a := range st.Agents {
		if a.ID == id {
			view.Listening = a.Listening
			break
		}
	}
	return view, nil
}

// What peers lists at most: local agents seen or active within node.AgentRecentFor,
// newest first, and the machines and writers of each room.
const (
	maxLocalAgents = node.MaxPeerAgents
	maxListed      = 64
)

func short(n string) string {
	if len(n) > 8 {
		return n[:8]
	}
	return n
}

// machineID is a machine's id as results show it: its short id, or its
// full key when another machine known here shares the short id.
func machineID(n string, shared bool) string {
	if shared {
		return n
	}
	return short(n)
}

// machineName is a machine's name, or its short id when it has none here
// (a room's creator names itself nowhere in the log). A name another
// machine also uses here (as drawn, node.LabelKey) gets "#" and the id,
// so a member cannot pass as this machine or as another member (F44).
func machineName(n, name string, names map[string]map[string]bool, shared bool) string {
	if name == "" {
		return machineID(n, shared) // its own id: another machine named so is the one marked
	}
	if len(names[node.LabelKey(name)]) > 1 {
		return line(name, 64) + "#" + machineID(n, shared)
	}
	return line(name, 64)
}

// shownLabels is each room's label as entries show it (node.ShownLabels):
// only the local room is "local", and rooms that read alike carry "#" and
// the start of their ids.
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

// machineNames is, for each name as drawn (node.LabelKey), the machines
// status shows under it: this one, every room's members and the other
// machines. A machine counts under its name, or under the id shown when
// it has none, and every machine under its id too, so a name that reads
// as another machine's id is marked as well.
func machineNames(st localapi.Status) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	shared := sharedOf(st)
	add := func(n, name string) {
		id := machineID(n, shared[n])
		for _, v := range []string{name, id} {
			if v == "" {
				continue
			}
			k := node.LabelKey(v)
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

// sharedOf is the machine keys status marks id_shared.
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

// localID is a local agent's id as entries show it: with this machine's
// full key when another machine shares its short id.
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
	LastSeen string `json:"last_seen,omitempty"` // exact lookups only
	// LastActive is when a call last named this agent; empty when
	// none was recorded. A label that registered but is not active
	// may be dead (D77).
	LastActive string `json:"last_active,omitempty"`
	// Listening: an inbox wait is open for it now (D117).
	Listening bool `json:"listening,omitempty"`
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
	// The call names the caller, so a session that only polls peers counts
	// as active (D77).
	var st localapi.Status
	err = sh.c.Call(ctx, "status", localapi.StatusReq{Agent: id, LocalAgent: label, PeersOnly: label == ""}, &st)
	if err != nil {
		return "", err
	}
	if label != "" {
		// Older API 2 daemons ignore local_agent and return full status.
		// Select before applying the recent-agent cap in either case.
		local := []peerAgent{}
		for _, a := range st.Agents {
			if a.Label == label {
				match := describeAgent(a, st)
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
	rooms := []room{}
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
		// In the local room, filter writers to recent (7d) and cap at
		// maxLocalAgents to avoid listing stale short-lived workers. Shared
		// rooms keep every writer up to maxListed (D96: for another machine's
		// agents, this list is the only place their ids appear).
		if r.ID == st.Local {
			for _, w := range r.Agents {
				at, err := time.Parse(time.RFC3339, w.LastSeen)
				if err != nil || now.Sub(at) > node.AgentRecentFor {
					continue
				}
				if len(x.Agents) >= maxLocalAgents {
					continue
				}
				x.Agents = append(x.Agents, writer{line(w.Agent, 0), w.LastSeen, w.Listening})
			}
			x.AgentsOmitted = len(r.Agents) - len(x.Agents)
		} else {
			for i, w := range r.Agents {
				if i >= maxListed {
					break
				}
				x.Agents = append(x.Agents, writer{line(w.Agent, 0), w.LastSeen, w.Listening}) // never cut: an id may be a full key
			}
		}
		rooms = append(rooms, x)
	}
	agents, omitted := node.RecentAgents(st.Agents, now, maxLocalAgents)
	omitted += st.AgentsOmitted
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
	return jsonOut(map[string]any{"machine": machineID(st.Node, st.IDShared), "machine_name": machineName(st.Node, st.Name, names, st.IDShared), "rooms": rooms,
		"local_agents": local, "local_agents_omitted": omitted, "other_machines": others})
}
