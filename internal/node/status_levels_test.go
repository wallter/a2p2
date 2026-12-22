package node

import (
	"slices"
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

func TestStatusGivesAnOldAgentsLevelsAsADefaultAndItsExceptions(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	ctx := t.Context()
	// Registered before D165: no default row, so all where no row says otherwise.
	before := func(label string) string {
		t.Helper()
		id := e.s.agentID(label, e.s.m.ID)
		if _, _, err := e.s.m.register(ctx, store.Agent{ID: id, Label: label, Harness: "test"}, store.LevelAll); err != nil {
			t.Fatal(err)
		}
		return id
	}
	rooms := []string{e.s.LocalRoom()}
	create := func(label string) {
		t.Helper()
		r, err := e.s.CreateRoom(ctx, label)
		if err != nil {
			t.Fatal(err)
		}
		rooms = append(rooms, r.ID)
	}
	old := before("old")
	for _, l := range []string{"one", "two", "three", "four"} {
		create(l)
	}
	few, fresh := before("few"), e.agent("fresh")
	create("five")
	e.level(old, rooms[5], store.LevelNone)
	e.level(fresh, rooms[1], store.LevelAll)

	st, err := e.s.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	level := func(agent, room string) string { // as a program reads the list
		for _, r := range []string{room, store.DefaultLevelRoom} {
			if i := slices.IndexFunc(st.Levels, func(l store.AgentLevel) bool { return l.Agent == agent && l.Room == r }); i >= 0 {
				return st.Levels[i].Level
			}
		}
		return store.LevelAll
	}
	for agent, want := range map[string]int{old: 3, few: 1, fresh: 2} {
		n := 0
		for _, l := range st.Levels {
			if l.Agent == agent {
				n++
			}
		}
		if n != want {
			t.Errorf("%s has %d rows, want %d: %+v", agent, n, want, st.Levels)
		}
		for _, r := range rooms {
			if got := e.level(agent, r, ""); level(agent, r) != got[0].Level {
				t.Errorf("%s in %s: status says %s, want %s", agent, r, level(agent, r), got[0].Level)
			}
		}
	}
}
