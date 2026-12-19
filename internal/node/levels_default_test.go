package node

import (
	"context"
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

func TestNewAgentsDefaultToAddressedAndGrandfatheredAgentsKeepAll(t *testing.T) {
	ctx := context.Background()
	e := newSurf(t)

	if _, _, err := e.s.m.register(ctx, store.Agent{ID: e.s.agentID("legacy", e.s.m.ID), Label: "legacy", Harness: "test"}, store.LevelAll); err != nil {
		t.Fatal(err)
	}
	legacy, err := e.s.Register(ctx, "test", "legacy", "/work/legacy")
	if err != nil {
		t.Fatal(err)
	}
	fresh := e.agent("fresh")
	sender := e.agent("sender")

	chatter := e.send(SendInput{Agent: sender, Text: "room-wide chatter"})
	addressed := e.send(SendInput{Agent: sender, To: []string{fresh}, Text: "direct ping"})

	if got := e.read(legacy.ID); len(got) != 1 || got[0].ID != chatter.ID {
		t.Fatalf("grandfathered agent saw %+v, want room-wide %s", got, chatter.ID)
	}
	gotFresh := e.read(fresh)
	if len(gotFresh) != 1 || gotFresh[0].ID != addressed.ID {
		t.Fatalf("new agent saw %+v, want only addressed %s", gotFresh, addressed.ID)
	}
	if human := e.read(e.s.HumanID()); len(human) != 1 || human[0].ID != chatter.ID {
		t.Fatalf("human saw %+v, want room-wide %s", human, chatter.ID)
	}

	team, err := e.s.CreateRoom(ctx, "team")
	if err != nil {
		t.Fatal(err)
	}
	e.send(SendInput{Agent: sender, Room: team.ID, Text: "team chatter"})
	if got := e.read(fresh); len(got) != 0 {
		t.Fatalf("new agent saw %d unaddressed entries in later room, want 0", len(got))
	}
	if got := e.read(legacy.ID); len(got) != 1 {
		t.Fatalf("grandfathered agent saw %d entries in later room, want 1", len(got))
	}

	if _, err := e.s.Levels(ctx, fresh, "local", store.LevelAll); err != nil {
		t.Fatal(err)
	}
	later, err := e.s.CreateRoom(ctx, "later")
	if err != nil {
		t.Fatal(err)
	}
	lv, err := e.s.Levels(ctx, fresh, "", "")
	if err != nil {
		t.Fatal(err)
	}
	byRoom := map[string]string{}
	for _, r := range lv {
		byRoom[r.Room] = r.Level
	}
	if byRoom[e.s.local] != store.LevelAll || byRoom[team.ID] != store.LevelAddressed || byRoom[later.ID] != store.LevelAddressed {
		t.Fatalf("per-room override leaked to default: %+v", lv)
	}

	if _, err := e.s.Levels(ctx, fresh, "", store.LevelAll); err != nil {
		t.Fatal(err)
	}
	afterAll, err := e.s.CreateRoom(ctx, "after-all")
	if err != nil {
		t.Fatal(err)
	}
	lv, err = e.s.Levels(ctx, fresh, afterAll.ID, "")
	if err != nil || len(lv) != 1 || lv[0].Level != store.LevelAll {
		t.Fatalf("all-rooms level did not update default for future rooms: %+v %v", lv, err)
	}
	rows, err := e.s.m.st.Levels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Agent == "fresh" {
			t.Fatalf("expected redundant levels rows cleaned after all-rooms all, still have %+v", row)
		}
	}
}
