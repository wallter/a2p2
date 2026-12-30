package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
)

func TestStatusShowsFileBudgetsAndKeepsQuietRoomsNearCapacity(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLIWith(t, answer(localapi.Prefix+"status", localapi.Status{
		Files: localapi.FilesUsage{Held: 400, Budget: 400},
		Rooms: []localapi.Room{
			{ID: "r_busy", Label: "busy", Files: &localapi.RoomFiles{Mode: "carry", Held: 89, Budget: 100}},
			{ID: "r_near", Label: "near", Quiet: true, Files: &localapi.RoomFiles{Mode: "keep", Held: 90, Budget: 100}},
			{ID: "r_quiet", Label: "quiet", Quiet: true, Files: &localapi.RoomFiles{Mode: "off", Held: 0, Budget: 100}},
			{ID: "r_older", Label: "older", Files: &localapi.RoomFiles{Mode: "carry", Held: 90}},
		},
	}))
	out, _, err := d.run(t, false, "", "status")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"400 bytes held of 400 bytes on this machine",
		"WARNING  machine file budget at least 90% used",
		"files: carry, 89 bytes held of 100 bytes",
		"files: keep, 90 bytes held of 100 bytes",
		"WARNING  room file budget at least 90% used",
		"a2p2 help files",
		"and 1 more room with nothing new",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.Count(out, "WARNING  room file budget") != 1 || strings.Contains(out, "90 bytes held of 0 bytes") {
		t.Fatalf("unexpected room warning or zero budget in\n%s", out)
	}
	out, _, err = d.run(t, false, "", "status", "--json")
	var brief shortStatus
	if err != nil || json.Unmarshal([]byte(out), &brief) != nil || brief.QuietRooms != 1 || len(brief.Rooms) != 3 || brief.Rooms[1].Label != "near" {
		t.Fatalf("status --json: %v\n%s", err, out)
	}
	out, _, err = d.run(t, false, "", "status", "--all")
	if err != nil || !strings.Contains(out, "files: off, 0 bytes held of 100 bytes") {
		t.Fatalf("status --all: %v\n%s", err, out)
	}
}
