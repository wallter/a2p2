package main

import (
	"io"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func TestInboxSaysOnceHowManyRoomPostsExpiredUnreadAndWhereTheyAre(t *testing.T) {
	t.Parallel()
	d := newSyncDaemon(t, nil)
	d.behind.Store(int64(node.RoomWideFor))
	bob := d.registerBob(t)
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
	d.behind.Store(0)
	run := func(name string, do func(*cmd, []string) error, args ...string) string {
		t.Helper()
		c := newCmd(t.Context(), name)
		c.fs.SetOutput(io.Discard)
		out := &syncOut{}
		c.cl, c.out, c.errOut, c.noSignals = d.cl, out, io.Discard, true
		if err := do(c, append(args, "--as", "bob", "--room", "team")); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	// A preview and a wait that prints neither say it nor use it up.
	if out := run("inbox", inbox, "--peek"); out != "no unread messages\n" {
		t.Fatal(out)
	}
	if _, err := d.s.Send(t.Context(), node.SendInput{Agent: alice.ID, Room: "team", Text: "fresh", To: []string{"bob"}}); err != nil {
		t.Fatal(err)
	}
	if out := run("wait", waitCmd, "--print"); !strings.Contains(out, "fresh") || strings.Contains(out, "older") {
		t.Fatal(out)
	}
	const older = "(1 older room post: see a2p2 history --room team)\n"
	if out := run("inbox", inbox); !strings.Contains(out, "fresh") || !strings.HasSuffix(out, older) {
		t.Fatal(out)
	}
	if out := run("inbox", inbox); out != "no unread messages\n" {
		t.Fatal(out)
	}
}
