package main

import (
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func TestInboxSaysOnceHowManyRoomPostsExpiredUnreadAndWhereTheyAre(t *testing.T) {
	d := newDaemonForCLI(t)
	cliClockBehind.Store(int64(node.RoomWideFor))
	t.Cleanup(func() { cliClockBehind.Store(0) })
	bob, err := d.s.Register(t.Context(), "test", "bob", "/w/bob")
	if err != nil {
		t.Fatal(err)
	}
	alice, err := d.s.Register(t.Context(), "test", "alice", "/w/alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.s.Levels(t.Context(), bob.ID, "", store.LevelAll); err != nil {
		t.Fatal(err)
	}
	if _, err := d.s.Send(t.Context(), node.SendInput{Agent: alice.ID, Room: "team", Text: "to the room"}); err != nil {
		t.Fatal(err)
	}
	cliClockBehind.Store(0)
	run := func(name string, args ...string) string {
		t.Helper()
		out, _, err := d.run(t, false, "", name, append(args, "--as", "bob", "--room", "team")...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	// A preview neither says it nor uses it up.
	if out := run("inbox", "--peek"); out != "no unread messages\n" {
		t.Fatal(out)
	}
	if _, err := d.s.Send(t.Context(), node.SendInput{Agent: alice.ID, Room: "team", Text: "fresh", To: []string{"bob"}}); err != nil {
		t.Fatal(err)
	}
	const older = "(1 older room post: see a2p2 history --room team)\n"
	if out := run("wait", "--settle", "0"); !strings.Contains(out, "fresh") || !strings.Contains(out, older) {
		t.Fatal(out)
	}
	if out := run("inbox"); !strings.Contains(out, "fresh") || strings.Contains(out, "older") {
		t.Fatal(out)
	}
	if out := run("inbox"); out != "no unread messages\n" {
		t.Fatal(out)
	}
}
