package main

import (
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func TestStatusShowsAJoinThatWaitsForItsAdmin(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	status := func(args ...string) string {
		out, _, err := d.run(t, true, "", "status", args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := status(); strings.Contains(out, "waiting to join") {
		t.Fatalf("no join: %q", out)
	}
	since := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, invite := range []string{"i1", "i2"} {
		if _, _, err := d.st.AddJoin(t.Context(), store.Join{Invite: invite, Room: "r_abc", Label: "lab net", Created: since}); err != nil {
			t.Fatal(err)
		}
		since = since.Add(time.Hour)
	}
	out := status()
	want := "joining  waiting to join lab net, since " + clock("2026-01-02T03:04:05Z") + "; cancel: a2p2 room leave 'lab net'\n"
	if strings.Count(out, "waiting to join") != 1 || !strings.Contains(out, want) {
		t.Fatalf("status %q, want %q", out, want)
	}
	if out := status("--json"); !strings.Contains(out, `"joining":[{"room":"r_abc","room_label":"lab net","since":"2026-01-02T03:04:05`) {
		t.Fatalf("status --json: %s", out)
	}
	if _, _, err := d.run(t, true, "yes\n", "room", "leave", "lab net"); err != nil {
		t.Fatal(err)
	}
	if out := status(); strings.Contains(out, "waiting to join") {
		t.Fatalf("after cancel: %q", out)
	}
}

func TestStatusSaysThatAJoinWasNotSentYet(t *testing.T) {
	t.Parallel()
	got := joiningLines(localapi.Status{Joining: []localapi.Joining{{Room: "r_abc", RoomLabel: "lab", NotSent: node.ReasonNotAccepted}}})
	if len(got) != 1 || strings.Contains(got[0], "waiting to join") || !strings.Contains(got[0], "run a2p2 join again") || !strings.HasSuffix(got[0], "cancel: a2p2 room leave lab") {
		t.Fatalf("%q", got)
	}
}

func TestCancellingAJoinNamedLikeAJoinedRoomKeepsTheRoom(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t) // it holds a room called team
	if _, _, err := d.st.AddJoin(t.Context(), store.Join{Invite: "i1", Room: "r_abc", Label: "team", Created: time.Now()}); err != nil {
		t.Fatal(err)
	}
	out, _, err := d.run(t, true, "", "status")
	if err != nil || !strings.Contains(out, "cancel: a2p2 room leave r_abc\n") {
		t.Fatalf("status %q %v", out, err)
	}
	if _, _, err := d.run(t, true, "yes\n", "room", "leave", "r_abc"); err != nil {
		t.Fatal(err)
	}
	if out, _, err = d.run(t, true, "", "status", "--all"); err != nil || strings.Contains(out, "waiting to join") || !strings.Contains(out, "team") {
		t.Fatalf("after cancel: %q %v", out, err)
	}
}
