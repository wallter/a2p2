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
	e.level(id, "", store.LevelAll)
	e.level(id, team.ID, store.LevelNone)
	before := e.level(id, "", "")

	if _, err := e.s.Register(ctx, "test", "wrapped", "/work/wrapped"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Register(ctx, "mcp", "wrapped", "/work/other"); err != nil {
		t.Fatal(err)
	}
	later, err := e.s.CreateRoom(ctx, "later")
	if err != nil {
		t.Fatal(err)
	}
	if got := e.level(id, later.ID, ""); len(got) != 1 || got[0].Level != store.LevelAll {
		t.Fatalf("a later room did not start at the kept default: %+v", got)
	}
	after := e.level(id, "", "")[:len(before)]
	if len(after) != len(before) {
		t.Fatalf("before %+v after %+v", before, after)
	}
	for i := range before {
		if before[i] != after[i] {
			t.Fatalf("before %+v after %+v", before, after)
		}
	}
}
