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
	st.Local = "r_local"
	st.Rooms = []localapi.Room{
		{ID: "r_local", Label: "local"},
		{ID: "r_shared", Label: "shared", Agents: []localapi.Writer{
			{Agent: "remote@deadbeef", LastSeen: now.Add(-node.AgentRecentFor - 48*time.Hour).UTC().Format(time.RFC3339)},
		}},
	}
	for i := range maxLocalAgents + 5 {
		st.Agents = append(st.Agents, store.Agent{ID: fmt.Sprintf("new%02d@0a0a0a0a", i), LastSeen: now})
		st.Rooms[0].Agents = append(st.Rooms[0].Agents, localapi.Writer{Agent: fmt.Sprintf("w%02d@0a0a0a0a", i), LastSeen: now.UTC().Format(time.RFC3339)})
	}
	for i := range 7 {
		st.Agents = append(st.Agents, store.Agent{ID: fmt.Sprintf("old%02d@0a0a0a0a", i), LastSeen: now.Add(-node.AgentRecentFor - time.Hour)})
		st.Rooms[0].Agents = append(st.Rooms[0].Agents, localapi.Writer{Agent: fmt.Sprintf("oldw%02d@0a0a0a0a", i), LastSeen: now.Add(-node.AgentRecentFor - time.Hour).UTC().Format(time.RFC3339)})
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
		Rooms   []struct {
			Agents        []struct{ Agent string } `json:"agents_seen_writing"`
			AgentsOmitted int                      `json:"agents_seen_writing_omitted"`
		} `json:"rooms"`
	}
	s := ok(t, cs, "peers", nil)
	if err := json.Unmarshal([]byte(s), &p); err != nil || len(p.Local) != maxLocalAgents || p.Omitted != 5+7 || strings.Contains(s, "old0") ||
		len(p.Rooms) != 2 || len(p.Rooms[0].Agents) != maxLocalAgents || p.Rooms[0].AgentsOmitted != 5+7 || strings.Contains(s, "oldw0") ||
		len(p.Rooms[1].Agents) != 1 || p.Rooms[1].Agents[0].Agent != "remote@deadbeef" {
		t.Fatalf("%v: %d listed, %d omitted, rooms %+v\n%s", err, len(p.Local), p.Omitted, p.Rooms, s)
	}
	if s := ok(t, cs, "send", map[string]any{"text": "hi", "to": []string{"bob@2b802b12"}}); !strings.Contains(s, "2b802b12 (last 2026-11-28T19:51Z)") {
		t.Fatalf("send: %s", s)
	}
}

// An older API 2 daemon ignores local_agent and returns full status.
func TestPeersFindsOneOlderLocalAgentBeyondTheRoster(t *testing.T) {
	now := time.Now()
	st := localapi.Status{Node: strings.Repeat("a", 64), IDShared: true}
	for i := range maxLocalAgents + 1 {
		st.Agents = append(st.Agents, store.Agent{ID: fmt.Sprintf("worker%d@aaaaaaaa", i), LastSeen: now})
	}
	st.Agents = append(st.Agents, store.Agent{
		ID: "reviewer@aaaaaaaa", Label: "reviewer", Harness: "test", Cwd: "/private",
		LastSeen: now.Add(-2 * node.AgentRecentFor),
	})
	c := fakeDaemon(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/register":
			_ = json.NewEncoder(w).Encode(store.Agent{ID: "alice@aaaaaaaa"})
		case "/v2/status":
			var req localapi.StatusReq
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Agent != "alice@aaaaaaaa" {
				t.Errorf("caller lost: %+v %v", req, err)
			}
			_ = json.NewEncoder(w).Encode(st)
		}
	}))
	cs := connect(t, c, "alice")
	all := ok(t, cs, "peers", nil)
	if strings.Contains(all, "reviewer") {
		t.Fatal("older registration leaked into normal roster")
	}
	found := ok(t, cs, "peers", map[string]any{"local_agent": "reviewer"})
	var p struct {
		Local []peerAgent `json:"local_agents"`
	}
	if err := json.Unmarshal([]byte(found), &p); err != nil || len(p.Local) != 1 ||
		p.Local[0].Agent != "reviewer@"+st.Node || p.Local[0].LastSeen == "" ||
		strings.Contains(found, "/private") || strings.Contains(found, "worker") || strings.Contains(found, "rooms") {
		t.Fatalf("lookup: %s %v", found, err)
	}
	if got := ok(t, cs, "peers", map[string]any{"local_agent": "review"}); got != `{"local_agents":[]}` {
		t.Fatalf("prefix matched: %s", got)
	}
	for _, label := range []string{"", "reviewer@aaaaaaaa", " reviewer"} {
		refusal(t, cs, "peers", map[string]any{"local_agent": label})
	}
	t.Logf("roster %d bytes, lookup %d bytes", len(all), len(found))
}

// Requirements: A1
func TestPeersCountsOlderAgentsAndDaemonOmissions(t *testing.T) {
	c := fakeDaemon(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/register" {
			_ = json.NewEncoder(w).Encode(store.Agent{ID: "alice@aaaaaaaa"})
			return
		}
		var req localapi.StatusReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !req.PeersOnly {
			t.Errorf("request %+v: %v", req, err)
		}
		st := localapi.Status{Node: strings.Repeat("a", 64), AgentsOmitted: 8}
		for i := range maxLocalAgents {
			st.Agents = append(st.Agents, store.Agent{ID: fmt.Sprintf("worker%d@aaaaaaaa", i), LastSeen: time.Now().Add(-2 * node.AgentRecentFor)})
		}
		_ = json.NewEncoder(w).Encode(st)
	}))
	s := ok(t, connect(t, c, "alice"), "peers", nil)
	var p struct {
		Omitted int `json:"local_agents_omitted"`
	}
	if err := json.Unmarshal([]byte(s), &p); err != nil || p.Omitted != 8+maxLocalAgents {
		t.Fatalf("peers %s: %v", s, err)
	}
}
