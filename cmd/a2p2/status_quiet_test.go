package main

import (
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func TestStatusCountsQuietRoomsInOneLine(t *testing.T) {
	t.Parallel()
	rooms := []localapi.Room{{ID: "r_1", Label: "busy"}, {ID: "r_2", Label: "sleeper", Quiet: true}, {ID: "r_3", Label: "dozer", Quiet: true}}
	of := []node.IdentityRoom{{ID: "r_1", Label: "busy", Level: "addressed"},
		{ID: "r_2", Label: "sleeper", Level: "addressed", Quiet: true}, {ID: "r_3", Label: "dozer", Level: "addressed", Quiet: true}}
	for _, tc := range []struct {
		path   string
		answer any
		args   []string
		want   string
		json   string
	}{
		{localapi.Prefix + "status", localapi.Status{Rooms: rooms}, nil,
			"and 2 more rooms with nothing new (a2p2 status --all lists all)", `"quiet_rooms":2`},
		{localapi.Prefix + "identity", localapi.IdentityResp{Agent: "bob@aaaaaaaa", Rooms: of}, []string{"--agent", "bob"},
			"2 more rooms with nothing new (--all lists them)", `"quiet_rooms":2`},
	} {
		d := newDaemonForCLIWith(t, answer(tc.path, tc.answer))
		out, _, err := d.run(t, false, "", "status", tc.args...)
		if err != nil || !strings.Contains(out, tc.want) || strings.Contains(out, "sleeper") || !strings.Contains(out, "busy") {
			t.Fatalf("%v: %v\n%s", tc.args, err, out)
		}
		out, _, err = d.run(t, false, "", "status", append([]string{"--all"}, tc.args...)...)
		if err != nil || !strings.Contains(out, "sleeper") || strings.Contains(out, "nothing new") {
			t.Fatalf("--all %v: %v\n%s", tc.args, err, out)
		}
		out, _, err = d.run(t, false, "", "status", append([]string{"--json"}, tc.args...)...)
		if err != nil || !strings.Contains(out, tc.json) || strings.Contains(out, "sleeper") {
			t.Fatalf("--json %v: %v\n%s", tc.args, err, out)
		}
	}
}
