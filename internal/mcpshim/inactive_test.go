package mcpshim

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/store"
)

// lastUsedWeeksAgo moves the labels like old- back three weeks, and what they
// wrote with them.
func lastUsedWeeksAgo(t *testing.T, home string) {
	t.Helper()
	db, err := sql.Open("sqlite", store.FileURI(filepath.Join(home, "a2p2.db")))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	old := time.Now().Add(-21 * 24 * time.Hour).UnixMilli()
	if _, err := db.Exec(`UPDATE agents SET last_seen_at=?, last_active_at=? WHERE label LIKE 'old-%'`, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE records SET created=? WHERE agent LIKE 'old-%'`, old); err != nil {
		t.Fatal(err)
	}
}

func TestPeersLeavesOutAgentsThatAreNotActiveAndSaysSo(t *testing.T) {
	t.Parallel()
	d := newTestDaemon(t, "testbox")
	c, home := d.c, d.home
	a := connect(t, c, "alice")
	aid := agentID(t, a)
	old1, old2 := newWriter(t, c, "old-1"), newWriter(t, c, "old-2")
	createRoom(t, c, "team")
	for _, room := range []string{"local", "team"} {
		old1.send(localapi.SendReq{Room: room, Text: "done"})
		old2.send(localapi.SendReq{Room: room, Text: "done"})
	}
	// A running daemon remembers calls, and records one just after it answers.
	d.stop()
	lastUsedWeeksAgo(t, home)
	d.start()
	ok(t, a, "send", map[string]any{"text": "are you there", "to": []string{"old-2"}})

	type roster struct {
		Local []peerAgent `json:"local_agents"`
		Note  string      `json:"note"`
		Rooms []struct {
			Agents []struct {
				Agent string `json:"agent"`
			} `json:"agents_seen_writing"`
			Omitted int `json:"agents_seen_writing_omitted"`
		} `json:"rooms"`
		Omitted int `json:"local_agents_omitted"`
	}
	read := func() (p roster, s string) {
		s = ok(t, a, "peers", nil)
		if err := json.Unmarshal([]byte(s), &p); err != nil {
			t.Fatal(err)
		}
		return p, s
	}
	p, s := read()
	// alice and the person, who is listed however long ago they were here.
	if len(p.Local) != 2 || !strings.Contains(s, `"agent":"`+aid) || !strings.Contains(s, `"agent":"human@`) || p.Omitted != 2 || len(p.Rooms) != 2 ||
		len(p.Rooms[0].Agents) != 1 || p.Rooms[0].Omitted != 2 || strings.Contains(s, "old-1@") || strings.Contains(s, "old-2@") {
		t.Fatalf("roster: %s", s)
	}
	for _, want := range []string{"2 agents not active", "a2p2 status --all --json"} {
		if !strings.Contains(p.Note, want) {
			t.Errorf("note %q lacks %q", p.Note, want)
		}
	}
	found := ok(t, a, "peers", map[string]any{"local_agent": "old-1"})
	if !strings.Contains(found, "old-1@") || !strings.Contains(found, `"inactive":true`) {
		t.Fatalf("lookup: %s", found)
	}
	ok(t, a, "send", map[string]any{"text": "still there?", "to": []string{"old-1"}})
	old1.send(localapi.SendReq{Text: "back"})
	// A call is recorded as activity just after it answers.
	until(t, "old-1 to be listed again", func() bool {
		p, s = read()
		return p.Omitted == 1
	})
	if !strings.Contains(s, "old-1@") || p.Omitted != 1 || p.Rooms[0].Omitted != 1 {
		t.Fatalf("back: %s", s)
	}
}
