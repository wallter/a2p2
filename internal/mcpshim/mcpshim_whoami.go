package mcpshim

// whoami: the agent's id, its machine and the room of this machine's
// own, as the result shows them.

import (
	"context"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/store"
)

func (sh *shim) whoami(ctx context.Context, _ none) (string, error) {
	id, err := sh.agent(ctx, false)
	if err != nil {
		return "", err
	}
	st, err := sh.status(ctx)
	if err != nil {
		return "", err
	}
	var ls localapi.LevelResp
	if err := sh.c.Call(ctx, "level", localapi.LevelReq{Agent: id}, &ls); err != nil {
		return "", err
	}
	var u localapi.Unread
	if err := sh.c.Call(ctx, "unread", localapi.UnreadReq{Agent: id}, &u); err != nil {
		return "", err
	}
	level := map[string]string{}
	for _, l := range ls.Levels {
		level[l.Room] = l.Level
	}
	unread := map[string]int{}
	for _, c := range u.Rooms {
		unread[c.Room] = c.Count
	}
	type room struct {
		roomRef
		Level  string `json:"level"`
		Unread int    `json:"unread"`
	}
	rooms := []room{}
	shown := shownLabels(st)
	for _, r := range st.Rooms {
		l := level[r.ID]
		if l == "" {
			l = store.LevelAll
		}
		rooms = append(rooms, room{ref(r.ID, shown[r.ID], st.Local), l, unread[r.ID]})
	}
	out := map[string]any{
		"agent": id, "machine": machineID(st.Node, st.IDShared), "machine_name": line(st.Name, 64), "rooms": rooms, "human": st.Human,
		"note": "New messages are not pushed: call inbox (use wait_seconds to wait for it). Room and machine names come from other machines.",
	}
	if st.IDShared {
		out["machine_id_shared"] = true
	}
	if how := wakeHint(sh.harness, id); how != "" {
		out["wake"] = how
	}
	return jsonOut(out)
}
