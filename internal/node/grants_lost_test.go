package node

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/grants"
	"github.com/wallter/a2p2/internal/remote"
	"github.com/wallter/a2p2/internal/store"
)

// sharing is a with a room that b has joined.
func sharing(t *testing.T) (clock *time.Time, a, b *allowSide, room string) {
	t.Helper()
	clock, _, a, b, room = allowPair(t)
	ready(t, a, b, room)
	if _, err := b.allowedJoin(a.allowedInvite(room)); err != nil {
		t.Fatal(err)
	}
	return clock, a, b, room
}

func (a *allowSide) grant(computer string, lasts time.Duration, may ...string) grants.View {
	a.t.Helper()
	ask := grants.Ask{Computer: computer, May: may, Lasts: lasts}
	until, text, err := a.s.Grants().Offer(context.Background(), ask)
	if err != nil {
		a.t.Fatal(err)
	}
	g, err := a.s.Grants().Give(context.Background(), ask, until, text)
	if err != nil {
		a.t.Fatal(err)
	}
	return g
}

func (a *allowSide) wantRights(what, computer string, want ...remote.Right) {
	a.t.Helper()
	got, err := a.s.Grants().Rights(context.Background(), computer)
	if err != nil || !slices.Equal(got, want) {
		a.t.Fatalf("%s: rights %v %v, want %v", what, got, err, want)
	}
}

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
	if err := a.s.Grants().UseConfig(t.Context(), []grants.Entry{{Computer: b.id, May: []remote.Right{remote.See}, Until: a.clock.Add(30 * 24 * time.Hour)}}); err != nil {
		t.Fatal(err)
	}
	a.wantRights("an entry", b.id, remote.See)
	c.change(room, Change{Kind: core.EntryRemove, Target: b.id})
	a.pull(room, c)
	a.wantRights("no room shared", b.id)
	c.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: b.name})
	a.pull(room, c)
	a.wantRights("a room shared again", b.id, remote.See)
}

func TestAGrantIsShownUntilItIsDismissedAndAgainWhenItEndsByItself(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock, a, b, _ := sharing(t)
	shown := func() int {
		t.Helper()
		as, err := a.s.Alerts(ctx, 0)
		if err != nil {
			t.Fatal(err)
		}
		return len(slices.DeleteFunc(as, func(x Alert) bool { return !strings.HasPrefix(x.ID, grants.IDPrefix) }))
	}
	g := a.grant(b.id, time.Hour, "see")
	if shown() != 1 {
		t.Fatal("a new grant is no alert")
	}
	if err := a.s.Grants().Dismiss(ctx, g.ID, g.Rev); err != nil || shown() != 0 {
		t.Fatalf("dismissed: %v", err)
	}
	if st, err := a.s.Status(ctx); err != nil || len(st.Grants) != 1 {
		t.Fatalf("status leaves out an open grant: %+v %v", st.Grants, err)
	}
	*clock = clock.Add(2 * time.Hour)
	if err := a.s.Grants().Settle(ctx); err != nil || shown() != 1 {
		t.Fatalf("the end of a grant is no alert: %v", err)
	}
	a.grant(b.id, time.Hour, "see")
	if gs, err := a.s.Grants().Stop(ctx, ""); err != nil || len(gs) != 1 {
		t.Fatalf("stopped %v %v", gs, err)
	}
	if shown() != 1 {
		t.Fatal("what the person stopped is an alert")
	}
}

func TestOurRemovalFromTheLastSharedRoomEndsTerminalGrantsEvenOnReadmission(t *testing.T) {
	t.Parallel()
	for name, apart := range map[string]bool{"two pulls": true, "one pull": false} {
		t.Run(name, func(t *testing.T) {
			a, b, c, room := inOneRoom(t)
			a.grant(b.id, 0, "see")
			c.change(room, Change{Kind: core.EntryRemove, Target: a.id})
			if apart {
				a.pull(room, c)
				a.wantEnded("our removal", store.EndedNoSharedRoom)
				a.wantRights("our removal", b.id)
			}
			c.change(room, Change{Kind: core.EntryAdd, Target: a.id, Name: a.name})
			a.pull(room, c)
			if !slices.Contains(a.state(room).Members, a.id) {
				t.Fatal("we were not readmitted")
			}
			a.wantEnded("our readmission", store.EndedNoSharedRoom)
			ms, err := a.s.m.st.RoomMembers(t.Context(), room)
			if err != nil || !slices.ContainsFunc(ms, func(m store.RoomMember) bool { return m.Node == a.id && m.Member }) {
				t.Fatalf("stored membership after readmission: %v, %v", ms, err)
			}
			a.again()
			a.wantRights("after restart", b.id)
			a.wantEnded("after restart", store.EndedNoSharedRoom)
		})
	}
}

func TestOurRemovalOnlySuspendsAConfigGrantAndStopsNewTerminalGrants(t *testing.T) {
	t.Parallel()
	a, b, c, room := inOneRoom(t)
	if err := a.s.Grants().UseConfig(t.Context(), []grants.Entry{{Computer: b.id, May: []remote.Right{remote.See}, Until: a.clock.Add(time.Hour)}}); err != nil {
		t.Fatal(err)
	}
	a.wantRights("before our removal", b.id, remote.See)
	c.change(room, Change{Kind: core.EntryRemove, Target: a.id})
	checked := false
	a.m.testHook = func(point string) error {
		if point == "ingest:publish" {
			checked = true
			if rights, err := a.s.Grants().Rights(t.Context(), b.id); err != nil || len(rights) != 0 {
				t.Errorf("after commit before publication: %v, %v", rights, err)
			}
		}
		return nil
	}
	a.pull(room, c)
	a.m.testHook = nil
	if !checked || !a.r.SharesRoom(b.id) {
		t.Fatal("missing publication check or peer discovery lost a known peer")
	}
	a.wantRights("no shared room", b.id)
	if _, _, err := a.s.Grants().Offer(t.Context(), grants.Ask{Computer: b.id, May: []string{"see"}}); err == nil {
		t.Fatal("offered a grant without mutual membership")
	}
	c.change(room, Change{Kind: core.EntryAdd, Target: a.id, Name: a.name})
	a.pull(room, c)
	a.wantRights("shared again", b.id, remote.See)
}

func TestOurRemovalKeepsAGrantOnlyWhileAnotherRoomIsShared(t *testing.T) {
	t.Parallel()
	a, b, c, room := inOneRoom(t)
	other := a.create("another")
	a.change(other, Change{Kind: core.EntryAdd, Target: b.id, Name: b.name})
	a.grant(b.id, 0, "see")
	c.change(room, Change{Kind: core.EntryRemove, Target: a.id})
	a.pull(room, c)
	a.wantRights("one shared room", b.id, remote.See)
	if err := a.r.Leave(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	a.wantEnded("the other room left", store.EndedNoSharedRoom)
}

func TestASetAsideRoomPreservesTheGrantButGivesNoRights(t *testing.T) {
	t.Parallel()
	a, b, _, room := inOneRoom(t)
	a.grant(b.id, 0, "see")
	quarantineBad(t, a.lnode, room)
	a.surface()
	a.wantRights("set aside", b.id)
	if gs, err := a.st.Grants(t.Context()); err != nil || len(gs) != 1 || !gs[0].Open() {
		t.Fatalf("set aside ended the grant: %+v, %v", gs, err)
	}
	if err := a.r.Leave(t.Context(), room); err != nil {
		t.Fatal(err)
	}
	a.wantEnded("left the set-aside room", store.EndedNoSharedRoom)
}

func TestUnrelatedAdmissionKeepsGrantDuringPublication(t *testing.T) {
	t.Parallel()
	a, b, c, room := inOneRoom(t)
	a.grant(b.id, 0, "see")
	third := newLNode(t, "third", a.clock)
	c.change(room, Change{Kind: core.EntryAdd, Target: third.id, Name: "third"})
	checked := false
	a.m.testHook = func(point string) error {
		if point == "ingest:publish" {
			checked = true
			a.wantRights("unrelated admission", b.id, remote.See)
		}
		return nil
	}
	a.pull(room, c)
	a.m.testHook = nil
	if !checked {
		t.Fatal("no publication")
	}
	a.wantRights("after publication", b.id, remote.See)
}
