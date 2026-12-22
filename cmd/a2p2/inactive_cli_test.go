package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// longGone registers agents that last used a2p2 three weeks ago, and then the
// ones that are here now; a message to old-2 arrives after it left.
func longGone(t *testing.T, d *daemonForCLI) {
	t.Helper()
	t.Cleanup(func() { cliClockBehind.Store(0) })
	join := func(labels ...string) {
		for _, l := range labels {
			a, err := d.s.Register(t.Context(), "test", l, "/w/"+l)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := d.s.Send(t.Context(), node.SendInput{Agent: a.ID, Text: "from " + l}); err != nil {
				t.Fatal(err)
			}
		}
	}
	cliClockBehind.Store(int64(21 * 24 * time.Hour))
	join("old-1", "old-2", "old-3")
	cliClockBehind.Store(0)
	join("alice", "active-1")
	a, err := d.s.Register(t.Context(), "test", "alice", "/w/alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.s.Send(t.Context(), node.SendInput{Agent: a.ID, Text: "are you there", To: []string{"old-2"}}); err != nil {
		t.Fatal(err)
	}
}

func TestStatusAndRoomListLeaveOutAgentsThatAreNotActiveAndSaySo(t *testing.T) {
	d := newDaemonForCLI(t)
	longGone(t, d)
	for _, tc := range []struct {
		args    []string
		seeAll  string
		command string
	}{
		{[]string{"status"}, "a2p2 status --all", "status"},
		{[]string{"room", "list", "local"}, "a2p2 room list local --json", "room list"},
	} {
		out, _, err := d.run(t, false, "", tc.args[0], tc.args[1:]...)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"active-1@", "alice@", "3 not active", tc.seeAll} {
			if !strings.Contains(out, want) {
				t.Errorf("%s lacks %q:\n%s", tc.command, want, out)
			}
		}
		for _, no := range []string{"old-1@", "old-2@", "old-3@"} {
			if strings.Contains(out, no) {
				t.Errorf("%s lists %s:\n%s", tc.command, no, out)
			}
		}
	}

	raw, _, err := d.run(t, false, "", "status", "--all", "--json")
	var st localapi.Status
	if err != nil || json.Unmarshal([]byte(raw), &st) != nil {
		t.Fatal(raw, err)
	}
	if len(st.Agents) != 6 {
		t.Fatalf("json: %d agents", len(st.Agents))
	}
	raw, _, err = d.run(t, false, "", "status", "--json")
	var short shortStatus
	if err != nil || json.Unmarshal([]byte(raw), &short) != nil || len(short.Agents) != 3 || short.AgentsOmitted != 3 {
		t.Fatalf("short json: %v\n%s", err, raw)
	}
	for _, l := range short.Levels {
		if strings.HasPrefix(l.Agent, "old-") {
			t.Errorf("short json keeps the level of a hidden agent: %+v", l)
		}
	}
	for _, w := range short.Rooms[0].Agents {
		if strings.HasPrefix(w.Agent, "old-") {
			t.Errorf("short json keeps a hidden writer: %+v", w)
		}
	}
	raw, _, err = d.run(t, false, "", "room", "list", "local", "--json")
	var rl localapi.RoomsResp
	if err != nil || json.Unmarshal([]byte(raw), &rl) != nil || len(rl.Rooms) != 1 {
		t.Fatal(raw, err)
	}
	var inactive int
	for _, w := range rl.Rooms[0].Agents {
		if w.Inactive {
			inactive++
		}
	}
	if len(rl.Rooms[0].Agents) != 5 || inactive != 3 {
		t.Fatalf("json keeps every writer and marks the inactive: %+v", rl.Rooms[0].Agents)
	}

	// It is still addressed by its id, and is listed again once it is back.
	if _, _, err := d.run(t, false, "", "send", "--as", "alice", "--to", "old-1", "still there?"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.run(t, false, "", "inbox", "--as", "old-1"); err != nil {
		t.Fatal(err)
	}
	out, _, err := d.run(t, false, "", "status")
	if err != nil || !strings.Contains(out, "old-1@") || !strings.Contains(out, "2 not active") {
		t.Fatalf("back: %s %v", out, err)
	}
}
