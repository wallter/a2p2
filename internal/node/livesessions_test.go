package node

import (
	"context"
	"testing"
	"time"
)

func TestLiveSessionsNameTheirAgents(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, _ := openActiveSurface(t, time.Now)
	folder, shared, crowded := t.TempDir(), t.TempDir(), t.TempDir()
	name := func(session, label string) {
		t.Helper()
		if _, err := s.RegisterIn(ctx, Registration{Harness: "claude", Label: label, Names: true, Session: Session{ID: session}}); err != nil {
			t.Fatal(err)
		}
	}
	name("claude:own", "fixer")
	name("claude:x", "twins")
	name("codex:y", "twins")
	name("claude:closed", "alone") // not open: it shares with nobody
	name("claude:z", "alone")
	for _, a := range [][2]string{{"", folder}, {"", shared}, {"one", crowded}, {"two", crowded}} {
		if _, err := s.Register(ctx, "opencode", a[0], a[1]); err != nil {
			t.Fatal(err)
		}
	}
	found := LiveSessions{Notes: []SessionNote{{"pi", "x"}}, Sessions: []LiveSession{
		{Harness: "claude", ID: "own"}, {Harness: "claude", ID: "x"}, {Harness: "codex", ID: "y"}, {Harness: "claude", ID: "z"},
		{Harness: "claude", ID: "new", Folder: folder},
		{Harness: "opencode", ID: "1", Folder: folder, ByFolder: true},
		{Harness: "opencode", ID: "2", Folder: shared, ByFolder: true}, {Harness: "opencode", ID: "3", Folder: shared, ByFolder: true},
		{Harness: "opencode", ID: "4", Folder: crowded, ByFolder: true},
		{Harness: "opencode", ID: "5", Folder: "", ByFolder: true},
	}}
	s.live = func(context.Context) (LiveSessions, error) { return found, nil }
	got, err := s.LiveSessions(ctx)
	if err != nil || len(got.Sessions) != len(found.Sessions) || len(got.Notes) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	const unused, several, folderOfMany = "it has not used a2p2; tell it: take a name with a2p2 whoami", "several open sessions share its name; tell it: take another name with a2p2 whoami", "several agents use its folder"
	for i, want := range []struct{ label, whyNot string }{{"fixer", ""}, {"twins", several}, {"twins", several}, {"alone", ""}, {"", unused},
		{LabelOf("opencode", "", folder), ""}, {LabelOf("opencode", "", shared), several}, {LabelOf("opencode", "", shared), several},
		{"", folderOfMany}, {"", unused}} {
		id := ""
		if want.label != "" {
			id = s.agentID(want.label, s.m.ID)
		}
		if at := got.Sessions[i]; at.Agent != id || at.WhyNot != want.whyNot || at.CanWrite != (want.whyNot == "") {
			t.Errorf("%+v, want %+v", at, want)
		}
	}
	if found.Sessions[0].Agent != "" {
		t.Error("the shared answer was changed")
	}
}
