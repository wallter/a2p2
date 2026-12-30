package localapi

import (
	"fmt"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
)

func TestFileSendReportsLowLocalSpaceWithoutPredictingRemoteSpace(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name          string
		room, machine int64
		ask           bool
		want          string
	}{
		{"below", 20000, 40000, false, ""},
		{"room", 10000, 40000, false, "room"},
		{"machine", 30000, 10000, false, "machine"},
		{"both", 10000, 10000, false, "room"},
		{"pending", 10000, 40000, true, "room"},
		{"full", 9000, 40000, true, "room"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newFilesMachine(t)
			m.st.SetFileBudgets(tc.room, tc.machine)
			call[RoomFiles](t, m.c, "room/files", RoomFilesReq{Room: "team", Ask: &tc.ask})
			req := SendReq{Agent: m.alice, Room: "team", To: []string{m.bob}, Text: "review",
				Files: []string{
					writeFile(t, "first.txt", strings.Repeat("x", 7000)),
					writeFile(t, "second.txt", strings.Repeat("y", 2000)),
				}}
			sent := call[SendResp](t, m.c, "send", req)
			if tc.ask && sent.State != node.RequestWaiting || !tc.ask && sent.State != node.RequestSent {
				t.Fatalf("send state %q", sent.State)
			}
			notes := strings.Join(sent.Notes, " ")
			if tc.want == "" {
				if strings.Contains(notes, "file space") {
					t.Fatalf("unexpected warning %q", notes)
				}
				return
			}
			// A completed send also holds the file list. This is the only room with files.
			usage := call[RoomFiles](t, m.c, "room/files", RoomFilesReq{Room: "team"})
			free := min(tc.room, tc.machine) - usage.Held
			want := fmt.Sprintf("%s has %d bytes free", tc.want, free)
			for _, part := range []string{want, "local file space", "Other computers", "a2p2 help files"} {
				if !strings.Contains(notes, part) {
					t.Fatalf("missing %q in %q", part, notes)
				}
			}
			if tc.room == tc.machine && !strings.Contains(notes, "this machine has ") {
				t.Fatalf("missing machine limit: %q", notes)
			}
			req.Files = nil
			plain := call[SendResp](t, m.c, "send", req)
			if strings.Contains(strings.Join(plain.Notes, " "), "file space") {
				t.Fatalf("text send: %q", plain.Notes)
			}
		})
	}
}
