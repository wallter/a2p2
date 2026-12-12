package mcpshim

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// peers lists at most maxLocalAgents of this machine's agents, none that
// finished a while ago, and counts the rest; a send to a quiet machine
// says so in its note.
func TestPeersCapsRecentAgentsAndASendsNoteNamesAQuietMachine(t *testing.T) {
	now := time.Now()
	var st localapi.Status
	for i := range maxLocalAgents + 5 {
		st.Agents = append(st.Agents, store.Agent{ID: fmt.Sprintf("new%02d@0a0a0a0a", i), LastSeen: now})
	}
	for i := range 7 {
		st.Agents = append(st.Agents, store.Agent{ID: fmt.Sprintf("old%02d@0a0a0a0a", i), LastSeen: now.Add(-node.AgentRecentFor - time.Hour)})
	}
	c := fakeDaemon(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var v any = struct{}{}
		switch r.URL.Path {
		case "/v2/register":
			v = store.Agent{ID: "alice@0a0a0a0a"}
		case "/v2/status":
			v = st
		case "/v2/room/list":
			v = localapi.RoomsResp{}
		case "/v2/send":
			v = localapi.SendResp{ID: "m1", To: []string{"bob@2b802b12"}, Quiet: []localapi.QuietMachine{{Machine: "2b802b12", LastHeard: "2026-11-28T19:51:23.719Z"}}}
		}
		_ = json.NewEncoder(w).Encode(v)
	}))
	cs := connect(t, c, "alice")
	var p struct {
		Local   []struct{ Agent string } `json:"local_agents"`
		Omitted int                      `json:"local_agents_omitted"`
	}
	s := ok(t, cs, "peers", nil)
	if err := json.Unmarshal([]byte(s), &p); err != nil || len(p.Local) != maxLocalAgents || p.Omitted != 5+7 || strings.Contains(s, "old0") {
		t.Fatalf("%v: %d listed, %d omitted\n%s", err, len(p.Local), p.Omitted, s)
	}
	if s := ok(t, cs, "send", map[string]any{"text": "hi", "to": []string{"bob@2b802b12"}}); !strings.Contains(s, "2b802b12 (last 2026-11-28T19:51Z)") {
		t.Fatalf("send: %s", s)
	}
}
