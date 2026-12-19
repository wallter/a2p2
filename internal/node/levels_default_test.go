package node

import (
	"context"
	"sync"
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

func TestAllRoomLevelChangeCommitsAtomicallyUnderConcurrencyAndCancellation(t *testing.T) {
	ctx := context.Background()
	e := newSurf(t)
	if _, err := e.s.CreateRoom(ctx, "team"); err != nil {
		t.Fatal(err)
	}
	sender, bob := e.agent("sender"), e.agent("bob")

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := e.s.Levels(cancelled, bob, "", store.LevelAll); err == nil {
		t.Fatal("cancelled all-room level change succeeded")
	}
	afterCancel, err := e.s.CreateRoom(ctx, "after-cancel")
	if err != nil {
		t.Fatal(err)
	}
	lv, err := e.s.Levels(ctx, bob, "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range lv {
		if r.Level != store.LevelAddressed {
			t.Fatalf("cancelled change partially committed %+v (afterCancel=%s)", lv, afterCancel.ID)
		}
	}

	for iter := range 12 {
		if _, err := e.s.Levels(ctx, bob, "", store.LevelAddressed); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		var directID string
		wg.Add(3)
		go func() {
			defer wg.Done()
			if _, err := e.s.Levels(ctx, bob, "", store.LevelNone); err != nil {
				t.Errorf("iter %d none: %v", iter, err)
			}
		}()
		go func() {
			defer wg.Done()
			directID = e.send(SendInput{Agent: sender, Text: "direct", To: []string{bob}}).ID
		}()
		go func() {
			defer wg.Done()
			if _, err := e.s.Levels(ctx, bob, "", store.LevelAll); err != nil {
				t.Errorf("iter %d all: %v", iter, err)
			}
		}()
		wg.Wait()

		lv, err := e.s.Levels(ctx, bob, "", "")
		if err != nil {
			t.Fatal(err)
		}
		want := lv[0].Level
		for _, r := range lv[1:] {
			if r.Level != want {
				t.Fatalf("iter %d split room levels after concurrent all-room change: %+v", iter, lv)
			}
		}
		rows, err := e.s.m.st.Levels(ctx)
		if err != nil {
			t.Fatal(err)
		}
		def := store.LevelAll
		for _, row := range rows {
			if row.Agent == "bob" && row.Room == store.DefaultLevelRoom {
				def = row.Level
			}
			if row.Agent == "bob" && row.Room != store.DefaultLevelRoom {
				t.Fatalf("iter %d leftover per-room override %+v alongside all-room %s", iter, row, want)
			}
		}
		if def != want {
			t.Fatalf("iter %d default level %q disagrees with room levels %q", iter, def, want)
		}
		in := e.read(bob)
		sk, err := e.s.Skipped(ctx, bob, LocalLabel, "", 50)
		if err != nil {
			t.Fatal(err)
		}
		inInbox := false
		for _, m := range in {
			if m.ID == directID {
				inInbox = true
			}
		}
		inSkipped := false
		for _, m := range sk {
			if m.ID == directID {
				inSkipped = true
			}
		}
		if inInbox && inSkipped {
			t.Fatalf("iter %d direct message %s both in inbox and skipped", iter, directID)
		}
		if !inInbox && !inSkipped {
			t.Fatalf("iter %d direct message %s lost (level=%s)", iter, directID, want)
		}
	}
}
