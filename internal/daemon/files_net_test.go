package daemon

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

const fileDeadline = 25 * time.Second

func newOutbound(t *testing.T, name string) *machine {
	m := newMachineWith(t, name, nil)
	m.setNet(node.NetworkOutbound)
	return m
}

func sendFile(t *testing.T, m *machine, agent, room, name, data string) (string, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	w := call[localapi.SendFilesResp](m, "send", localapi.SendReq{Agent: agent, Room: room, Text: "numbers attached", Files: []string{p}})
	if w.State != node.RequestSent {
		t.Fatalf("send = %+v", w)
	}
	return w.Message, core.SHA384Hex([]byte(data))
}

func within(t *testing.T, d time.Duration, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(d); !cond(); {
		if time.Now().After(deadline) {
			t.Fatalf("%s did not happen within %s", what, d)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func listArrives(t *testing.T, reader *machine, agent, room, msg, sha, data string) {
	t.Helper()
	start := time.Now()
	within(t, fileDeadline, "the file list on "+reader.node[:8], func() bool {
		h := call[localapi.Entries](reader, "history", localapi.HistoryReq{Room: room, Agent: agent})
		i := slices.IndexFunc(h.Entries, func(e localapi.Entry) bool { return e.ID == msg })
		return i >= 0 && !h.Entries[i].FilesPending && len(h.Entries[i].Files) == 1 && h.Entries[i].Files[0].SHA384 == sha
	})
	left := fileDeadline - time.Since(start)
	fr := call[localapi.FetchResp](reader, "fetch", localapi.FetchReq{Agent: agent, Room: room, SHA384: sha, WaitMS: left.Milliseconds()})
	if fr.State != node.FetchHere {
		t.Fatalf("fetch after %s = %+v", time.Since(start), fr)
	}
	got, err := os.ReadFile(fr.Path)
	if err != nil || string(got) != data {
		t.Fatalf("the copy at %s holds %q, %v", fr.Path, got, err)
	}
}

func TestAListenerGetsTheListAndTheFileFromAnAuthorThatOnlyDialsOut(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("starts daemons")
	}
	a, b := newMachine(t, "alpha"), newOutbound(t, "beta")
	room := call[localapi.Room](a, "room/create", localapi.RoomReq{Room: "team"}).ID
	ann := a.agent("ann")
	join(t, a, b, room, localapi.InviteReq{}, false)
	bea := b.agent("bea")
	data := "q2,revenue\nnorth,12\nsouth,7\n"
	msg, sha := sendFile(t, b, bea, room, "report.csv", data)
	listArrives(t, a, ann, room, msg, sha, data)
}

func TestAReaderThatOnlyDialsOutGetsTheListAndTheFileFromAListeningAuthor(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("starts daemons")
	}
	a, b := newMachine(t, "alpha"), newOutbound(t, "beta")
	room := call[localapi.Room](a, "room/create", localapi.RoomReq{Room: "team"}).ID
	ann := a.agent("ann")
	join(t, a, b, room, localapi.InviteReq{}, false)
	bea := b.agent("bea")
	data := "from the machine that listens\n"
	msg, sha := sendFile(t, a, ann, room, "notes.txt", data)
	listArrives(t, b, bea, room, msg, sha, data)
}

func TestTwoMachinesThatOnlyDialOutShareAFileThroughTheMemberThatListensAndCarries(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("starts daemons")
	}
	a, b, c := newMachine(t, "alpha"), newOutbound(t, "beta"), newOutbound(t, "gamma")
	room := call[localapi.Room](a, "room/create", localapi.RoomReq{Room: "team"}).ID
	join(t, a, b, room, localapi.InviteReq{}, false)
	join(t, a, c, room, localapi.InviteReq{}, false)
	bea, cy := b.agent("bea"), c.agent("cy")
	eventually(t, "the outbound machines to know each other as members", func() bool {
		var rl localapi.RoomsResp
		return b.c.Call(t.Context(), "room/list", localapi.RoomListReq{Room: room}, &rl) == nil && len(rl.Rooms) == 1 && len(rl.Rooms[0].Members) == 3
	})
	data := "behind two walls, through the one that listens\n"
	msg, sha := sendFile(t, b, bea, room, "wall.txt", data)
	listArrives(t, c, cy, room, msg, sha, data)
}
