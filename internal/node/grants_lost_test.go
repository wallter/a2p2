package node

import (
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/remote"
	"github.com/wallter/a2p2/internal/store"
)

func (a *allowSide) wantEnded(what, why string) {
	a.t.Helper()
	gs, err := a.s.m.st.Grants(a.t.Context()) // as stored: nothing settles them here
	if err != nil || len(gs) != 1 || gs[0].Why != why {
		a.t.Fatalf("%s: %+v %v, want %q", what, gs, err, why)
	}
}

// inOneRoom is c, the admin of a room with a and b; a holds the room's log.
func inOneRoom(t *testing.T) (a, b *allowSide, c *lnode, room string) {
	t.Helper()
	clock, jn := lclock(), newJoinNet()
	a, b, c = newAllowSide(t, "a", clock, jn), newAllowSide(t, "b", clock, jn), newLNode(t, "c", clock)
	room = c.create("team")
	for _, n := range []*allowSide{a, b} {
		c.change(room, Change{Kind: core.EntryAdd, Target: n.id, Name: n.name})
	}
	a.pin(room, c)
	a.pull(room, c)
	return a, b, c, room
}

func TestAComputerThatIsRemovedAndAdmittedAgainNeedsANewGrant(t *testing.T) {
	t.Parallel()
	for name, apart := range map[string]bool{"two pulls": true, "both entries in one pull": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a, b, c, room := inOneRoom(t)
			a.grant(b.id, 0, "see", "write")
			a.wantRights("given", b.id, remote.See, remote.Write)
			c.change(room, Change{Kind: core.EntryRemove, Target: b.id})
			if apart {
				a.pull(room, c)
				a.wantEnded("at the removal", store.EndedNoSharedRoom)
			}
			c.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: b.name})
			a.pull(room, c)
			if !a.r.SharesRoom(b.id) {
				t.Fatal("not admitted again")
			}
			a.wantRights("admitted again", b.id)
			a.wantEnded("admitted again", store.EndedNoSharedRoom)
			a.grant(b.id, 0, "see")
			a.wantRights("a new grant", b.id, remote.See)
		})
	}
}

func TestAGrantStaysWhileAnotherRoomIsShared(t *testing.T) {
	t.Parallel()
	a, b, c, room := inOneRoom(t)
	other := a.create("second")
	a.change(other, Change{Kind: core.EntryAdd, Target: b.id, Name: b.name})
	a.grant(b.id, 0, "see")
	c.change(room, Change{Kind: core.EntryRemove, Target: b.id})
	c.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: b.name})
	a.pull(room, c)
	a.wantRights("one of two rooms", b.id, remote.See)
	a.again()
	a.wantRights("after a restart", b.id, remote.See)
	if err := a.r.Leave(t.Context(), room); err != nil {
		t.Fatal(err)
	}
	a.wantRights("one room left here", b.id, remote.See)
	if err := a.r.Leave(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	a.wantEnded("the last room left here", store.EndedNoSharedRoom)
}

func TestAnotherChangeOfTheOnlySharedRoomKeepsAGrant(t *testing.T) {
	t.Parallel()
	a, b, c, room := inOneRoom(t)
	a.grant(b.id, 0, "see")
	for _, ch := range []Change{{Kind: core.EntryAdmin, Target: b.id}, {Kind: core.EntryAdd, Target: junkNode(1), Name: "j"}, {Kind: core.EntryRemove, Target: junkNode(1)}} {
		c.change(room, ch)
		a.pull(room, c)
		a.wantRights(string(ch.Kind), b.id, remote.See)
	}
}

// The creator of a room is a member by no entry until it is removed once.
func TestTheCreatorOfTheRoomNeedsANewGrantTooWhenItComesBack(t *testing.T) {
	t.Parallel()
	a, b, c, room := inOneRoom(t)
	for _, n := range []*allowSide{a, b} { // with two admins, a change of one takes two votes
		c.change(room, Change{Kind: core.EntryAdmin, Target: n.id})
		a.pull(room, c)
	}
	a.change(room, Change{Kind: core.EntryAdmin, Target: b.id})
	a.grant(c.id, 0, "see")
	a.change(room, Change{Kind: core.EntryRemove, Target: c.id})
	a.wantRights("one vote", c.id, remote.See)
	b.pin(room, c)
	b.pull(room, a.lnode)
	b.change(room, Change{Kind: core.EntryRemove, Target: c.id})
	b.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: c.name})
	a.pull(room, b.lnode)
	if !a.r.SharesRoom(c.id) {
		t.Fatal("not admitted again")
	}
	a.wantRights("the creator came back", c.id)
}

func TestAConfigEntryOutlivesTheLossOfTheSharedRoom(t *testing.T) {
	t.Parallel()
	a, b, c, room := inOneRoom(t)
	a.entries(ConfigGrant{Computer: b.id, May: []remote.Right{remote.See}, Until: a.clock.Add(30 * 24 * time.Hour)})
	a.wantRights("an entry", b.id, remote.See)
	c.change(room, Change{Kind: core.EntryRemove, Target: b.id})
	a.pull(room, c)
	a.wantRights("no room shared", b.id)
	c.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: b.name})
	a.pull(room, c)
	a.wantRights("a room shared again", b.id, remote.See)
}

func TestAGrantIsRefusedWhenTheSharedRoomIsLostBeforeTheYes(t *testing.T) {
	t.Parallel()
	a, b, c, room := inOneRoom(t)
	g, err := a.s.grant(GrantAsk{Computer: b.id, May: []string{"see"}}, a.clock.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	c.change(room, Change{Kind: core.EntryRemove, Target: b.id})
	a.pull(room, c)
	g.ID = "g_1"
	if err := a.st.AddGrant(t.Context(), g); err == nil {
		t.Fatal("stored without a shared room")
	}
}
