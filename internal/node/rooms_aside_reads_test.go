package node

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func TestARoomSetAsideKeepsUndecidedTextUndecided(t *testing.T) {
	t.Parallel()
	for _, aside := range []bool{false, true} {
		t.Run(fmt.Sprint("set aside ", aside), func(t *testing.T) {
			ctx := context.Background()
			a, b, room := twoAdmins(t)
			a.register("alice")
			a.send(room, "alice", "u1")
			for _, r := range a.records(room) {
				b.take(r)
			}
			a2 := newLNodeAs(t, "a2", "a", a.clock)
			a2.pin(room, a)
			a2.register("alice")
			x1 := a2.send(room, "alice", "x1")
			e := newLNode(t, "e", a.clock)
			b.change(room, Change{Kind: core.EntryAdd, Target: e.id, Name: "eee"})
			e.pin(room, b)
			e.pull(room, b)
			e.register("erin")
			if out := e.take(recordOf(t, a2, room, x1)); out != store.OutcomeStored {
				t.Fatalf("x1: %s", out)
			}
			mine := e.send(room, "erin", "mine")
			if aside {
				quarantineBad(t, e, room)
			}
			*e.clock = e.clock.Add(store.Retention + 24*time.Hour)
			for _, en := range e.inbox(room, "erin") {
				if en.ID == x1 {
					t.Fatalf("undecided text shown: %+v", en)
				}
			}
			if err := e.m.Prune(ctx); err != nil {
				t.Fatal(err)
			}
			if h, _ := e.held(room, x1); h.Reason != store.ReasonMissing {
				t.Fatalf("undecided text after a prune: %+v", h)
			}
			if h, _ := e.held(room, mine); h.Reason != store.ReasonExpired {
				t.Fatalf("own text past retention after a prune: %q", h.Reason)
			}
		})
	}
}

func TestSeenAndTheFilesSettingOfARoomSetAsideAreRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := lclock()
	a := newLNode(t, "a", clock)
	a.register("alice")
	bad := a.create("bad")
	good := a.create("good")
	quarantineBad(t, a, bad)
	s, err := OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: "solo", Book: addrbook.NewBook()})
	if err != nil {
		t.Fatal(err)
	}
	refused := func(what string, err error) {
		t.Helper()
		var ue *UserError
		if !errors.As(err, &ue) || ue.CodeOf() != ErrorNotAllowed || !strings.Contains(ue.Msg, QuarantineText) {
			t.Fatalf("%s for a room set aside: %v", what, err)
		}
	}
	_, err = a.m.Seen(ctx, bad, "alice", nil)
	refused("seen", err)
	if _, err := a.m.Seen(ctx, good, "alice", nil); err != nil {
		t.Fatalf("seen in another room: %v", err)
	}
	before, err := s.RoomFiles(ctx, bad, "")
	if err != nil {
		t.Fatalf("reading the files setting: %v", err)
	}
	next := store.FilesKeep
	if before.Mode == store.FilesKeep {
		next = store.FilesOff
	}
	_, err = s.RoomFiles(ctx, bad, next)
	refused("files setting", err)
	if after, err := s.RoomFiles(ctx, bad, ""); err != nil || after.Mode != before.Mode {
		t.Fatalf("files setting after a refusal: %+v %v (was %q)", after, err, before.Mode)
	}
	if v, err := s.RoomFiles(ctx, good, next); err != nil || v.Mode != next {
		t.Fatalf("files setting of another room: %+v %v", v, err)
	}
}

func TestTheFileSweepOfARoomSetAsideDropsOnlyWhatRetentionRequires(t *testing.T) {
	t.Parallel()
	for _, aside := range []bool{false, true} {
		t.Run(fmt.Sprint("set aside ", aside), func(t *testing.T) {
			ctx := context.Background()
			ns := filesNet(t, "a", "b")
			a, b := ns[0], ns[1]
			room := fileRoom(t, a, b)
			msg, res := a.sendFiles(room, "alice", "see the file", writeSource(t, "x.txt", "the bytes"))
			sha := res.Files[0].SHA384
			b.pullAll(room, a)
			b.tickFiles()
			b.inbox(room, "agent-b")
			if r, err := b.fetch(room, "agent-b", sha); err != nil || heldFor(t, b, room, sha, msg) == "" {
				t.Fatalf("fetch: %+v %v", r, err)
			}
			void := func(db *sql.DB) {
				exec(t, db, `UPDATE room_members SET admitted = 0 WHERE room = ? AND node = ?`, room, a.id)
			}
			if aside {
				create := b.r.rooms[room].createID
				editLog(t, b.lnode, func(db *sql.DB) {
					exec(t, db, `UPDATE log SET sig = ? WHERE room = ? AND id = ?`, make([]byte, core.SignatureSize), room, create)
					void(db)
				})
				if !b.r.isQuarantined(room) {
					t.Fatal("room not set aside")
				}
			} else {
				editLog(t, b.lnode, void)
			}
			b.attachFiles()
			if how := heldFor(t, b, room, sha, msg); how == "" {
				t.Fatal("dropped by the start's sweep")
			}
			*b.clock = b.clock.Add(store.Retention + time.Hour)
			if err := b.f.SweepAll(ctx); err != nil {
				t.Fatal(err)
			}
			if how := heldFor(t, b, room, sha, msg); how != "" {
				t.Fatalf("held past retention: %q", how)
			}
		})
	}
}

func TestSeenAcrossRoomsConfirmsTheOthersWhenOneRoomIsSetAside(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := lclock()
	a := newLNode(t, "a", clock)
	a.register("alice")
	a.register("bob")
	bad := a.create("bad")
	good := a.create("good")
	a.send(bad, "bob", "b1")
	var first []store.Read
	for _, e := range a.inbox(bad, "alice") {
		first = append(first, store.Read{Key: e.Key, Version: e.Version})
	}
	if res, err := a.m.Seen(ctx, bad, "alice", first); err != nil || len(res) != 1 || !res[0].Confirmed {
		t.Fatalf("seen b1: %+v %v", res, err)
	}
	a.send(bad, "bob", "b2")
	a.send(good, "bob", "g1")
	quarantineBad(t, a, bad)
	s, err := OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: "solo", Book: addrbook.NewBook()})
	if err != nil {
		t.Fatal(err)
	}
	agent := "alice@" + short(a.m.ID)
	v, err := s.Inbox(ctx, agent, "", InboxOpts{})
	if err != nil {
		t.Fatal(err)
	}
	var rs []store.Read
	for _, room := range []string{bad, good} {
		for _, e := range v.Entries {
			if e.Room == room {
				rs = append(rs, store.Read{Key: e.Key, Version: e.Version})
			}
		}
	}
	if len(rs) != 2 || v.Entries[0].Room == v.Entries[1].Room {
		t.Fatalf("all-rooms inbox: %+v", v.Entries)
	}
	res, err := s.Seen(ctx, agent, rs)
	if err != nil {
		t.Fatalf("seen across rooms: %v", err)
	}
	if res[0].Confirmed || res[0].Reason != SeenNotShown || !res[1].Confirmed {
		t.Fatalf("seen results: %+v", res)
	}
	v, err = s.Inbox(ctx, agent, "", InboxOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Entries) != 1 || v.Entries[0].Room != bad {
		t.Fatalf("inbox after seen: %+v", v.Entries)
	}
}
