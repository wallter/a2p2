package mcpshim

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func TestALeadBriefsAWorkerBeforeItsSessionStartsAndTheWorkerReadsItFirst(t *testing.T) {
	t.Parallel()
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
	if want := "held for " + worker + " until it first uses a2p2 on this machine, then unread for it (while among this machine's newest 10000 messages)."; !strings.HasSuffix(r.Note, want) {
		t.Fatalf("send note %q, want it to end %q", r.Note, want)
	}
	w := connect(t, c, "worker")
	if who := ok(t, w, "whoami", nil); !strings.Contains(who, `"unread":1`) {
		t.Fatalf("whoami %s", who)
	}
	es := parseEntries(t, ok(t, w, "inbox", nil))
	if len(es) != 1 || es[0].Text != "your brief" {
		t.Fatalf("first inbox %+v", es)
	}
	if s := ok(t, lead, "send", map[string]any{"text": "again", "to": []string{to}}); strings.Contains(s, "held for") {
		t.Fatalf("a send to a registered worker: %s", s)
	}
}

func TestTheLargestSendResultWithTheNotRegisteredNoteStaysSmall(t *testing.T) {
	t.Parallel()
	var ids []string
	var quiet []localapi.QuietMachine
	for i := 0; i < core.MaxTo; i++ {
		ids = append(ids, fmt.Sprintf("%064d@%064x", i, i))
		quiet = append(quiet, localapi.QuietMachine{Machine: fmt.Sprintf("%064x", i), LastHeard: "2026-11-28T19:51:23.719Z"})
	}
	out, err := jsonOut(sentOf(localapi.SendReq{}, localapi.SendResp{State: node.RequestSent, Message: strings.Repeat("a", 32), Room: "r_" + strings.Repeat("b", 32),
		RoomLabel: strings.Repeat("c", 64), To: ids, NotRegistered: ids, Quiet: quiet}, "", ""))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("largest send result: %d bytes", len(out))
	if len(out) >= 10000 {
		t.Fatalf("send result of %d bytes", len(out))
	}
}

func TestTheSendNoteDoesNotSayOtherMachinesFetchItInAOneMachineRoom(t *testing.T) {
	t.Parallel()
	id := strings.Repeat("a", 32)
	for _, x := range []struct {
		m    localapi.SendResp
		want string
	}{
		{localapi.SendResp{State: node.RequestSent, Message: id, Room: "r_x"}, "Queued for room; readers see it on their next inbox. Peers fetch it."},
		{localapi.SendResp{State: node.RequestSent, Message: id, Room: "r_x", OnlyMachine: true}, "Queued for room; readers see it on their next inbox."},
		{localapi.SendResp{State: node.RequestSent, Message: id, Room: "r_x", OnlyMachine: true, To: []string{"w@1a2b3c4d"}}, "Queued for recipients; they see it on their next inbox."},
	} {
		if s := sentOf(localapi.SendReq{Text: "@everyone"}, x.m, "", ""); s.Note != x.want {
			t.Fatalf("%+v: note %q", x.m, s.Note)
		}
	}
}
