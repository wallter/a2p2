package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
)

func registerLabels(t *testing.T, s *Store, labels ...string) {
	t.Helper()
	for _, l := range labels {
		if _, err := s.db.Exec(`INSERT INTO registrations (agent) VALUES (?)`, l); err != nil {
			t.Fatal(err)
		}
	}
}

func levelRows(t *testing.T, s *Store) map[string]string {
	t.Helper()
	ls, err := s.Levels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, l := range ls {
		out[l.Agent+"|"+l.Room] = l.Level
	}
	return out
}

func levelIn(t *testing.T, s *Store, agent, room string) string {
	t.Helper()
	var got string
	err := s.tx(context.Background(), func(tx *sql.Tx) error {
		var err error
		got, err = (&Reader{tx: tx}).Level(agent, room)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func createOther(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.CreateLogRoom(context.Background(), logRoom, "other", testCreate(t), nil, t0); err != nil {
		t.Fatal(err)
	}
}

func TestAGrandfatheredLabelIsAddressedInANewlyCreatedRoomAndKeepsAllInOlderOnes(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	registerLabels(t, s, "old")
	createOther(t, s)
	if got := levelIn(t, s, "old", logRoom); got != LevelAddressed {
		t.Fatalf("new room: %s", got)
	}
	if got := levelIn(t, s, "old", testRoom); got != LevelAll {
		t.Fatalf("older room: %s", got)
	}
}

func TestAGrandfatheredLabelIsAddressedInANewlyJoinedRoomAndAgainOnARejoin(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	ctx := context.Background()
	registerLabels(t, s, "old")
	j := Join{Invite: strings.Repeat("5", 64), Room: logRoom, Role: "member", Created: t0}
	if _, _, err := s.AddJoin(ctx, j); err != nil {
		t.Fatal(err)
	}
	if _, err := s.JoinLogRoom(ctx, j.Invite, 0, "team", testCreate(t), nil, t0); err != nil {
		t.Fatal(err)
	}
	if got := levelIn(t, s, "old", logRoom); got != LevelAddressed {
		t.Fatalf("joined room: %s", got)
	}
	if err := s.SetLevel(ctx, "old", logRoom, func(*Reader) (LevelPlan, error) { return LevelPlan{Level: LevelAll}, nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LeaveRoom(ctx, logRoom, t0); err != nil {
		t.Fatal(err)
	}
	j2 := Join{Invite: strings.Repeat("6", 64), Room: logRoom, Role: "member", Gen: 2, Created: t0}
	if _, _, err := s.AddJoin(ctx, j2); err != nil {
		t.Fatal(err)
	}
	if _, err := s.JoinLogRoom(ctx, j2.Invite, 2, "team", testCreate(t), nil, t0); err != nil {
		t.Fatal(err)
	}
	if got := levelIn(t, s, "old", logRoom); got != LevelAddressed {
		t.Fatalf("rejoined room: %s", got)
	}
}

func TestANewRoomLeavesLabelsWithADefaultRowAndThePersonAlone(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	registerLabels(t, s, "kept", "none", "human", "Human")
	for _, r := range []AgentLevel{{"kept", "", LevelAll}, {"none", "", LevelNone}} {
		if _, err := s.db.Exec(`INSERT INTO levels (agent, room, level) VALUES (?,?,?)`, r.Agent, r.Room, r.Level); err != nil {
			t.Fatal(err)
		}
	}
	before := len(levelRows(t, s))
	createOther(t, s)
	rows := levelRows(t, s)
	if len(rows) != before {
		t.Fatalf("rows written: %v", rows)
	}
	if got := levelIn(t, s, "none", logRoom); got != LevelNone {
		t.Fatalf("default none: %s", got)
	}
	if got := levelIn(t, s, "human", logRoom); got != LevelAll {
		t.Fatalf("person: %s", got)
	}
}

func TestAnExplicitPerRoomRowIsNotOverwrittenByRoomCreation(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	registerLabels(t, s, "old")
	if _, err := s.db.Exec(`INSERT INTO levels (agent, room, level) VALUES ('old', ?, 'all')`, logRoom); err != nil {
		t.Fatal(err)
	}
	createOther(t, s)
	if got := levelRows(t, s)["old|"+logRoom]; got != LevelAll {
		t.Fatalf("overwritten: %s", got)
	}
}

func TestAGrandfatheredLabelCanStillSetANewRoomToAll(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	ctx := context.Background()
	registerLabels(t, s, "old")
	createOther(t, s)
	if _, err := s.SetLevels(ctx, "old", []string{logRoom}, false, "", func(*Reader, string) (LevelPlan, error) {
		return LevelPlan{Level: LevelAll}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := levelIn(t, s, "old", logRoom); got != LevelAll {
		t.Fatalf("override: %s", got)
	}
}

func TestRoomCreationFailureAfterTheLevelRowsRollsBackTheRoomAndTheRows(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	registerLabels(t, s, "old")
	s.testHook = func(p string) error {
		if p == "room:levels" {
			return errors.New("injected")
		}
		return nil
	}
	row := testCreate(t)
	_, err := s.CreateLogRoom(context.Background(), logRoom, "team", row, nil, t0)
	s.testHook = nil
	if err == nil {
		t.Fatal("injected failure not returned")
	}
	if rows := levelRows(t, s); len(rows) != 0 {
		t.Fatalf("level rows kept: %v", rows)
	}
	rs, err := s.LogRooms(context.Background())
	if err != nil || len(rs) != 0 {
		t.Fatalf("room kept: %v %v", rs, err)
	}
}

func TestAnExplicitAllAcrossRoomsKeepsAllInRoomsCreatedLater(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	ctx := context.Background()
	registerLabels(t, s, "old")
	if _, err := s.SetLevels(ctx, "old", nil, true, LevelAll, nil); err != nil {
		t.Fatal(err)
	}
	createOther(t, s)
	if got := levelIn(t, s, "old", logRoom); got != LevelAll {
		t.Fatalf("explicit all lost: %s", got)
	}
	if _, ok := levelRows(t, s)["old|"+logRoom]; ok {
		t.Fatal("a per-room row was written for a label that chose all")
	}
}
