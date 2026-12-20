package node

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

func TestNewAgentsDefaultToAddressedAndGrandfatheredAgentsKeepAll(t *testing.T) {
	t.Parallel()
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
	if got := e.read(legacy.ID); len(got) != 0 {
		t.Fatalf("grandfathered agent saw %d unaddressed entries in later room, want 0 (D167)", len(got))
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
	var mine []store.AgentLevel
	for _, row := range rows {
		if row.Agent == "fresh" {
			mine = append(mine, row)
		}
	}
	if len(mine) != 1 || mine[0].Room != store.DefaultLevelRoom || mine[0].Level != store.LevelAll {
		t.Fatalf("want only the explicit default row (all) after all-rooms all, have %+v", mine)
	}
}

func TestAllRoomLevelChangeCommitsAtomicallyUnderConcurrencyAndCancellation(t *testing.T) {
	t.Parallel()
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

func TestSetLevelsRollsBackOnSecondRoomPlanFailure(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	team, err := e.s.CreateRoom(ctx, "team")
	if err != nil {
		t.Fatal(err)
	}
	sender, bob := e.agent("sender"), e.agent("bob")
	msg := e.send(SendInput{Agent: sender, Text: "room chatter"})

	if _, err := e.s.Levels(ctx, bob, LocalLabel, store.LevelNone); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("injected second room failure")
	seenRooms := 0
	_, err = e.s.m.st.SetLevels(ctx, "bob", nil, true, store.LevelAll, func(rd *store.Reader, room string) (store.LevelPlan, error) {
		seenRooms++
		if seenRooms == 1 {
			return store.LevelPlan{Level: store.LevelAll, Skip: []string{msg.ID}}, nil
		}
		return store.LevelPlan{}, boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("got err %v, want %v", err, boom)
	}

	lv, err := e.s.Levels(ctx, bob, "", "")
	if err != nil {
		t.Fatal(err)
	}
	byRoom := map[string]string{}
	for _, r := range lv {
		byRoom[r.Room] = r.Level
	}
	if byRoom[e.s.local] != store.LevelNone || byRoom[team.ID] != store.LevelAddressed {
		t.Fatalf("levels mutated after rollback: %+v", lv)
	}
	after, err := e.s.CreateRoom(ctx, "after-rollback")
	if err != nil {
		t.Fatal(err)
	}
	lv, err = e.s.Levels(ctx, bob, after.ID, "")
	if err != nil || len(lv) != 1 || lv[0].Level != store.LevelAddressed {
		t.Fatalf("default level mutated after rollback: %+v %v", lv, err)
	}
	if err := e.s.m.st.View(ctx, func(rd *store.Reader) error {
		sk, err := rd.Skips("bob", e.s.local)
		if err != nil {
			return err
		}
		if sk[msg.ID] {
			t.Fatalf("skip for %s persisted after rollback", msg.ID)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAllRoomLevelChangeIncludesRoomCreatedBeforeCommit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	sender, bob := e.agent("sender"), e.agent("bob")

	team, err := e.s.CreateRoom(ctx, "team")
	if err != nil {
		t.Fatal(err)
	}
	post := e.send(SendInput{Agent: sender, Room: team.ID, Text: "plain post before all"})

	ls, err := e.s.Levels(ctx, bob, "", store.LevelAll)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range ls {
		if r.Room == team.ID && r.Level == store.LevelAll {
			found = true
		}
	}
	if !found {
		t.Fatalf("all-room change missed new room %s: %+v", team.ID, ls)
	}
	if got := e.read(bob); len(got) != 0 {
		t.Fatalf("plain post leaked into live inbox after raising level: %+v", got)
	}
	sk, err := e.s.Skipped(ctx, bob, team.ID, "", 10)
	if err != nil || len(sk) != 1 || sk[0].ID != post.ID {
		t.Fatalf("expected plain post in skipped history, got %+v %v", sk, err)
	}
}
