package localapi

import (
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func TestAPersonsReplyClearsTheQuestionWithAndWithoutAFile(t *testing.T) {
	t.Parallel()
	m := newFilesMachine(t)
	human := call[store.Agent](t, m.c, "register", RegisterReq{Harness: node.HumanLabel, Label: node.HumanLabel}).ID
	open := func() int {
		qs, err := m.s.Questions(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return len(qs)
	}
	reply := func(name string, ask bool, files []string) {
		call[RoomFiles](t, m.c, "room/files", RoomFilesReq{Room: "team", Ask: &ask})
		q := call[SendResp](t, m.c, "send", SendReq{Agent: m.alice, Room: "team", Text: name + "?", To: []string{node.HumanLabel}})
		if open() != 1 {
			t.Fatalf("%s: the question is not open", name)
		}
		r := call[SendFilesResp](t, m.c, "send", SendReq{Agent: human, ReplyTo: q.ID, Thread: true, Text: "y", Files: files})
		if ask {
			if n := open(); n != 1 {
				t.Fatalf("%s: a reply that still waits closed the question (%d open)", name, n)
			}
			m.approve(t, r.Request)
		}
		if n := open(); n != 0 {
			t.Fatalf("%s: %d questions still open", name, n)
		}
	}
	reply("text", false, nil)
	reply("file sent at once", false, []string{writeFile(t, "a.log", "a log")})
	reply("file confirmed later", true, []string{writeFile(t, "b.log", "b log")})
}

func TestASendSaysALocalAddresseeHasBeenIdleForDaysAndSendsAnyway(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	alice := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "alice", Cwd: "/w/alice"}).ID
	call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "bob", Cwd: "/w/bob"})
	send := func() SendResp {
		return call[SendResp](t, a.c, "send", SendReq{Agent: alice, Text: "still on it?", To: []string{"bob"}})
	}
	if r := send(); len(r.IdleHere) != 0 {
		t.Fatalf("just registered: %+v", r.IdleHere)
	}
	a.ahead(node.IdleAfter - time.Hour)
	if r := send(); len(r.IdleHere) != 0 {
		t.Fatalf("under the limit: %+v", r.IdleHere)
	}
	a.ahead(3 * 24 * time.Hour)
	r := send()
	days := int((2*node.IdleAfter - time.Hour) / (24 * time.Hour))
	if r.ID == "" || len(r.IdleHere) != 1 || r.IdleHere[0].Agent != r.To[0] || r.IdleHere[0].IdleDays != days {
		t.Fatalf("idle: %+v", r)
	}
	if text := IdleText(r.IdleHere); !strings.Contains(text, r.To[0]+" (5 days)") {
		t.Fatalf("text: %q", text)
	}
}
