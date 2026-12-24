package node

import (
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

func TestARoomIsQuietOnceNothingHappensInItAndNobodyCares(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	ctx := t.Context()
	now := time.Now()
	e.now = func() time.Time { return now }
	e.restart()
	reader := e.agent("reader")
	quiet := func(want bool, when string) {
		t.Helper()
		who, err := e.s.Identity(ctx, reader)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range who.Rooms {
			if r.Label == "team" && r.Quiet != want || r.ID == e.s.local && r.Quiet {
				t.Fatalf("%s: %+v", when, r)
			}
		}
	}
	room, err := e.s.CreateRoom(ctx, "team")
	if err != nil {
		t.Fatal(err)
	}
	quiet(false, "a room just made")
	now = now.Add(IdleAfter + time.Hour)
	quiet(true, "three days later")
	if _, err := e.s.Levels(ctx, reader, room.ID, store.LevelNone); err != nil {
		t.Fatal(err)
	}
	quiet(false, "read at a level of its own")
}
