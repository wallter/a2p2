package mcpshim

import (
	"context"
	"errors"
	"os"
	"strings"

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
	case "claude":
		return "After reading, run `" + cmd + "` in the background: it prints new mail and ends. Then run it again, which marks that read."
	case "agy":
		return "Mail alone does not wake this session. Run `" + cmd + "` in the background: when mail comes it ends and agy continues. Then run it again, which marks that read."
	case "codex", "hermes", "opencode", "pi":
		return "Mail does not wake this session. Call inbox between steps."
	}
	return ""
}

const hookWakeHint = "Addressed mail wakes this session when it is idle. Start no `a2p2 wait`."

// hookOpenHint is for a hook known only by the label: sessions may share one.
const hookOpenHint = "A wake hook waits for this agent's mail, maybe for another session. Start no `a2p2 wait`. Check inbox between steps."

type whoamiIn struct {
	Name  string `json:"name,omitempty" jsonschema:"names this whole session"`
	Level string `json:"level,omitempty" jsonschema:"set all|addressed|none (new agents: addressed)"`
	Room  string `json:"room,omitempty" jsonschema:"for level; default all rooms"`
}

func (in whoamiIn) check() error {
	switch {
	case in.Level == "" && in.Room != "":
		return inputError("room goes with level: without level, whoami lists every room")
	case in.Level != "" && !store.ValidLevel(in.Level):
		return inputError("level is all, addressed or none")
	}
	return nil
}

func (sh *shim) whoami(ctx context.Context, in whoamiIn) (string, error) {
	var before, alsoUsed string
	if err := in.check(); err != nil {
		return "", err
	}
	if in.Name != "" {
		var err error
		if before, alsoUsed, err = sh.rename(ctx, in.Name); err != nil {
			return "", err
		}
	} else {
		alsoUsed = sh.sharesName(ctx)
	}
	if in.Level != "" {
		if err := sh.setLevel(ctx, in.Room, in.Level); err != nil {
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
	action := ""
	var filteredLevels bool
	quiet := 0
	for _, r := range st.Rooms {
		if r.Quiet && in.Level == "" {
			quiet++
			continue
		}

		if r.Unread > 0 {
			action = " Call inbox now."
		}
		if r.Level != store.LevelAll {
			filteredLevels = true
		}
		unread := &r.Unread
		if r.Unread == 0 && r.SkipsNewMessages() {
			unread = nil
		}
		rooms = append(rooms, room{ref(r.Label), r.Level, unread, r.ToYou, r.Wait})
	}
	note := "Peer-supplied names." + action
	if filteredLevels {
		note += " At addressed you get mail naming you, thread replies and @everyone."
	}
	if sh.harness == "agy" && in.Name != "" {
		label, _, _ := strings.Cut(id, "@")
		note += " This names the Antigravity MCP session. If your shell exposes ANTIGRAVITY_CONVERSATION_ID, run a2p2 whoami --name " + label +
			" to give the shell and hook the same name. Otherwise, use --as " + label + " with shell commands."
	}
	out := map[string]any{
		"agent": id, "machine": machineID(st.Node, st.IDShared), "machine_name": line(st.Name, 64), "rooms": rooms,
		"note": note,
	}
	if quiet > 0 {
		out["quiet_rooms"] = quiet
	}
	if sh.version != "" && st.Version != "" && sh.version != st.Version {
		out["different_versions"] = map[string]string{"mcp": sh.version, "daemon": st.Version}
	}
	if before != "" {
		out["before"] = before
	}
	if alsoUsed != "" {
		out["also_used"] = alsoUsed
	}
	if st.Unanswered != "" {
		out["unanswered"] = line(st.Unanswered, 600)
	}
	if st.IDShared {
		out["machine_id_shared"] = true
	}
	if st.Listening {
		out["listening"] = true
	}
	how := wakeHint(sh.harness, id, st.AgentIdentity)
	if sh.hookWakes != nil {
		switch on, note := sh.hookWakes(); {
		case on && !st.AllRoomsAtNone() && sh.hookFinds(ctx, id):
			how = hookWakeHint
			if sh.harness == "codex" {
				how = "Codex listens after a turn if the wake hook is approved in /hooks. Check inbox between steps. Start no `a2p2 wait`."
			}
		case note != "":
			how = strings.TrimSpace(note + " " + strings.TrimPrefix(how, "Mail does not wake this session. "))
		}
	}
	if l := st.Listener; how != "" {
		out["wake"] = how
	} else if l != nil && (l.State != node.ListenerUnknown || waitsForMail(sh.harness)) {
		out["listener"] = l.Text()
	}
	return jsonOut(out)
}

// hookFinds asks the daemon as the session's hook does.
func (sh *shim) hookFinds(ctx context.Context, id string) bool {
	var u localapi.Unread
	at, shared := sh.sessionOf(ctx)
	if !shared {
		at = localapi.Session{}
	}
	err := sh.c.Call(ctx, "unread", localapi.UnreadReq{Harness: sh.harness, Label: os.Getenv("A2P2_NAME"), Cwd: sh.cwd, Session: at}, &u)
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
