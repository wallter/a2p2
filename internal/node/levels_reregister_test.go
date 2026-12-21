package node

import (
	"context"
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

func TestReRegisteringAnAgentKeepsItsPerRoomAndDefaultLevels(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	id := e.agent("wrapped")
	team, err := e.s.CreateRoom(ctx, "team")
	if err != nil {
		t.Fatal(err)
	}
	e.level(id, "local", store.LevelAll)
	e.level(id, team.ID, store.LevelNone)
	e.level(id, "", store.LevelAll)
	e.level(id, team.ID, store.LevelNone)
	before := e.level(id, "", "")

	if _, err := e.s.Register(ctx, "test", "wrapped", "/work/wrapped"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Register(ctx, "mcp", "wrapped", "/work/other"); err != nil {
		t.Fatal(err)
	}
	after := e.level(id, "", "")
	if len(after) != len(before) {
		t.Fatalf("before %+v after %+v", before, after)
	}
	for i := range before {
		if before[i] != after[i] {
			t.Fatalf("before %+v after %+v", before, after)
		}
	}
}
