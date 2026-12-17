package mcpshim

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
)

func TestALeadBriefsAWorkerBeforeItsSessionStartsAndTheWorkerReadsItFirst(t *testing.T) {
	for _, spelling := range []string{"bare", "with machine"} {
		t.Run(spelling, func(t *testing.T) {
			briefWorkerFirst(t, spelling == "bare")
		})
	}
}

func briefWorkerFirst(t *testing.T, bare bool) {
	t.Helper()
	c := startDaemon(t)
	lead := connect(t, c, "lead")
	machine := strings.TrimPrefix(agentID(t, lead), "lead@")
	worker := "worker@" + machine
	to := worker
	if bare {
		to = "worker"
	}
	ok(t, lead, "send", map[string]any{"text": "room-wide before"})
	s := ok(t, lead, "send", map[string]any{"text": "your brief", "to": []string{to}})
	var r struct {
		Note string `json:"note"`
	}
	if err := json.Unmarshal([]byte(s), &r); err != nil {
		t.Fatal(err)
	}
	if want := "Held for " + worker + " until it registers on this machine, then unread for it (while among this machine's newest 10000 messages)."; !strings.HasSuffix(r.Note, want) {
		t.Fatalf("send note %q, want it to end %q", r.Note, want)
	}
	t.Logf("bytes the note adds for one addressee: %d", len(" "+noteHeld([]string{worker})))
	w := connect(t, c, "worker")
	if who := ok(t, w, "whoami", nil); !strings.Contains(who, `"unread":1`) {
		t.Fatalf("whoami %s", who)
	}
	es := parseEntries(t, ok(t, w, "inbox", nil))
	if len(es) != 1 || es[0].Text != "your brief" {
		t.Fatalf("first inbox %+v", es)
	}
	if s := ok(t, lead, "send", map[string]any{"text": "again", "to": []string{to}}); strings.Contains(s, "Held for") {
		t.Fatalf("a send to a registered worker: %s", s)
	}
}

func TestTheLargestSendResultWithTheNotRegisteredNoteStaysSmall(t *testing.T) {
	var ids []string
	var quiet []localapi.QuietMachine
	for i := 0; i < core.MaxTo; i++ {
		ids = append(ids, fmt.Sprintf("%064d@%064x", i, i))
		quiet = append(quiet, localapi.QuietMachine{Machine: fmt.Sprintf("%064x", i), LastHeard: "2026-11-28T19:51:23.719Z"})
	}
	out, err := jsonOut(sentOf(localapi.SendResp{ID: strings.Repeat("a", 32), Room: "r_" + strings.Repeat("b", 32),
		RoomLabel: strings.Repeat("c", 64), To: ids, NotRegistered: ids, Quiet: quiet}, ""))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("largest send result: %d bytes", len(out))
	if len(out) >= 10000 {
		t.Fatalf("send result of %d bytes", len(out))
	}
}

func TestTheSendNoteDoesNotSayOtherMachinesFetchItInAOneMachineRoom(t *testing.T) {
	id := strings.Repeat("a", 32)
	for _, x := range []struct {
		m    localapi.SendResp
		want string
	}{
		{localapi.SendResp{ID: id, Room: "r_x"}, "Queued for everyone in the room: each reads it on its next inbox call. Other machines fetch it."},
		{localapi.SendResp{ID: id, Room: "r_x", OnlyMachine: true}, "Queued for everyone in the room: each reads it on its next inbox call."},
		{localapi.SendResp{ID: id, Room: "r_x", OnlyMachine: true, To: []string{"w@1a2b3c4d"}}, "Queued for those in to: each reads it on its next inbox call."},
	} {
		if s := sentOf(x.m, ""); s.Note != x.want {
			t.Fatalf("%+v: note %q", x.m, s.Note)
		}
	}
}
