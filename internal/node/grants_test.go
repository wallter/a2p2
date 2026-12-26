package node

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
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

func (a *allowSide) grant(computer string, lasts time.Duration, may ...string) GrantView {
	a.t.Helper()
	ask := GrantAsk{Computer: computer, May: may, Lasts: lasts}
	until, text, err := a.s.OfferGrant(context.Background(), ask)
	if err != nil {
		a.t.Fatal(err)
	}
	g, err := a.s.GiveGrant(context.Background(), ask, until, text)
	if err != nil {
		a.t.Fatal(err)
	}
	return g
}

func (a *allowSide) wantRights(what, computer string, want ...remote.Right) {
	a.t.Helper()
	got, err := a.s.RemoteRights(context.Background(), computer)
	if err != nil || !slices.Equal(got, want) {
		a.t.Fatalf("%s: rights %v %v, want %v", what, got, err, want)
	}
}

func (a *allowSide) entries(es ...ConfigGrant) {
	a.t.Helper()
	if err := a.s.UseConfigGrants(context.Background(), es); err != nil {
		a.t.Fatal(err)
	}
}

func (a *allowSide) stopAll() {
	a.t.Helper()
	if gs, err := a.s.StopGrants(context.Background(), ""); err != nil || len(gs) != 1 {
		a.t.Fatalf("stopped %v %v", gs, err)
	}
}

func TestSharingARoomGivesAnotherComputerNoRight(t *testing.T) {
	t.Parallel()
	_, a, b, _ := sharing(t)
	a.wantRights("only a shared room", b.id)
	a.grant(b.id, 0, "see")
	a.wantRights("a grant to see", b.id, remote.See)
	a.wantRights("another computer", strings.Repeat("ab", 32))
	b.wantRights("the other way round", a.id)
}

func TestAGrantNeedsASharedRoomAFullIDAndKnownRights(t *testing.T) {
	t.Parallel()
	_, _, a, b, _ := allowPair(t)
	see := []string{"see"}
	for what, ask := range map[string]GrantAsk{
		"no shared room":    {Computer: b.id, May: see},
		"a short id":        {Computer: b.id[:12], May: see},
		"its own id":        {Computer: a.id, May: see},
		"an unknown right":  {Computer: b.id, May: []string{"see", "admin"}},
		"write without see": {Computer: b.id, May: []string{"write"}},
		"no right":          {Computer: b.id},
	} {
		_, text, err := a.s.OfferGrant(context.Background(), ask)
		if _, ok := AsUserError(err); !ok {
			t.Errorf("%s: offered %q, %v", what, text, err)
		}
	}
	_, c, d, _ := sharing(t)
	for _, lasts := range []time.Duration{-time.Hour, GrantMax + time.Hour} {
		if _, _, err := c.s.OfferGrant(context.Background(), GrantAsk{Computer: d.id, May: see, Lasts: lasts}); err == nil {
			t.Errorf("a grant for %v was offered", lasts)
		}
	}
}

func TestAGrantSaysInWordsWhatTheOtherComputerCanDo(t *testing.T) {
	t.Parallel()
	clock, a, b, _ := sharing(t)
	until, text, err := a.s.OfferGrant(context.Background(), GrantAsk{Computer: b.id, May: []string{"write", "see"}})
	if err != nil || !until.Equal(clock.Add(GrantDefault).Truncate(time.Millisecond)) {
		t.Fatalf("until %v, %v", until, err)
	}
	for _, w := range []string{b.id, "can read all your sessions and messages here and write as you until " + until.Format("2 January 2006"),
		"can direct your agents, also those that ask for no permission"} {
		if !strings.Contains(text, w) {
			t.Errorf("the offer lacks %q:\n%s", w, text)
		}
	}
	if _, err := a.s.GiveGrant(context.Background(), GrantAsk{Computer: b.id, May: []string{"see", "write"}}, until, text+"x"); err == nil {
		t.Error("given with another text than the one shown")
	}
	if _, text, _ := a.s.OfferGrant(context.Background(), GrantAsk{Computer: b.id, May: []string{"see"}}); strings.Contains(text, "write as you") || strings.Contains(text, "direct your agents") {
		t.Errorf("only see: %s", text)
	}
}

func TestAnExpiredGrantGivesNothingAlsoWhenTheClockIsSetBack(t *testing.T) {
	t.Parallel()
	clock, a, b, _ := sharing(t)
	start := *clock
	a.grant(b.id, time.Hour, "see", "write")
	*clock = start.Add(time.Hour - time.Second)
	a.wantRights("the last second", b.id, remote.See, remote.Write)
	*clock = start.Add(time.Hour)
	a.wantRights("at its end", b.id)
	if err := a.s.SettleGrants(context.Background()); err != nil {
		t.Fatal(err)
	}
	*clock = start
	a.wantRights("the clock set back after it ended", b.id)
	gs, err := a.s.Grants(context.Background())
	if err != nil || len(gs) != 1 || gs[0].Why != store.EndedTime {
		t.Fatalf("%+v %v", gs, err)
	}
}

func TestLeavingTheLastSharedRoomEndsAGrantAtOnceAndForGood(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, a, b, room := sharing(t)
	a.grant(b.id, 0, "see")
	a.change(room, Change{Kind: core.EntryRemove, Target: b.id})
	a.wantRights("removed from the room", b.id)
	gs, err := a.s.Grants(ctx)
	if err != nil || len(gs) != 1 || gs[0].Why != store.EndedNoSharedRoom || !gs[0].Shown() {
		t.Fatalf("%+v %v", gs, err)
	}
}

func TestStopBeatsTheConfigFile(t *testing.T) {
	t.Parallel()
	clock, a, b, _ := sharing(t)
	entry := ConfigGrant{Computer: b.id, May: []remote.Right{remote.See, remote.Write}, Until: clock.Add(30 * 24 * time.Hour)}
	a.entries(entry)
	a.wantRights("an entry", b.id, remote.See, remote.Write)
	a.entries(entry)
	if gs, _ := a.s.Grants(t.Context()); len(gs) != 1 {
		t.Fatalf("the same entry at the next start made another grant: %+v", gs)
	}
	a.stopAll()
	a.entries(entry)
	a.wantRights("the entry still in the file", b.id)
	a.again()
	a.entries(entry)
	a.wantRights("after a restart", b.id)
	a.entries()
	a.entries(entry)
	a.wantRights("taken out and written again", b.id)
	changed := entry
	changed.Until = entry.Until.Add(24 * time.Hour)
	a.entries(changed)
	a.wantRights("a changed entry", b.id, remote.See, remote.Write)
}

func TestAConfigEntryCountsWhileItIsThereAndARoomIsShared(t *testing.T) {
	t.Parallel()
	clock, _, a, b, room := allowPair(t)
	entry := ConfigGrant{Computer: b.id, May: []remote.Right{remote.See}, Until: clock.Add(30 * 24 * time.Hour)}
	a.entries(entry)
	a.wantRights("before a room is shared", b.id)
	ready(t, a, b, room)
	if _, err := b.allowedJoin(a.allowedInvite(room)); err != nil {
		t.Fatal(err)
	}
	a.settle()
	a.wantRights("once they share one", b.id, remote.See)
	a.entries()
	a.wantRights("taken out of the file", b.id)
	a.entries(entry)
	a.wantRights("put back, never stopped", b.id, remote.See)
	*clock = entry.Until
	a.wantRights("its day is over", b.id)
	a.entries(entry) // and is no fault
	a.wantRights("its day is over, read again", b.id)
	if err := a.s.UseConfigGrants(t.Context(), []ConfigGrant{{Computer: a.id, May: entry.May, Until: entry.Until}}); err == nil {
		t.Error("an entry for this computer itself was taken")
	}
}

func TestANewerGrantTakesThePlaceOfTheOneBefore(t *testing.T) {
	t.Parallel()
	clock, a, b, _ := sharing(t)
	entry := ConfigGrant{Computer: b.id, May: []remote.Right{remote.See, remote.Write}, Until: clock.Add(30 * 24 * time.Hour)}
	a.entries(entry)
	a.grant(b.id, time.Hour, "see")
	a.wantRights("less, at a terminal", b.id, remote.See)
	a.entries(entry)
	a.wantRights("the older entry, read again", b.id, remote.See)
}

func TestTheLinkHearsWhenTheComputersThatMayAskChange(t *testing.T) {
	t.Parallel()
	_, a, b, _ := sharing(t)
	told := 0
	a.s.grants.tell = func() { told++ }
	want := func(what string, n int, ids ...string) {
		t.Helper()
		got, err := a.s.GrantedComputers(t.Context())
		if err != nil || told != n || !slices.Equal(got, ids) && len(got)+len(ids) > 0 {
			t.Fatalf("%s: told %d times, %v %v", what, told, got, err)
		}
	}
	a.grant(b.id, 0, "see")
	want("given", 1, b.id)
	a.grant(b.id, 0, "see", "write")
	want("more rights, the same computer", 2, b.id)
	if err := a.s.SettleGrants(t.Context()); err != nil {
		t.Fatal(err)
	}
	want("nothing new", 2, b.id)
	a.stopAll()
	want("stopped", 3)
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
		return len(slices.DeleteFunc(as, func(x Alert) bool { return !strings.HasPrefix(x.ID, GrantPrefix) }))
	}
	g := a.grant(b.id, time.Hour, "see")
	if shown() != 1 {
		t.Fatal("a new grant is no alert")
	}
	if err := a.s.DismissGrant(ctx, g.ID, g.Rev); err != nil || shown() != 0 {
		t.Fatalf("dismissed: %v", err)
	}
	if st, err := a.s.Status(ctx); err != nil || len(st.Grants) != 1 {
		t.Fatalf("status leaves out an open grant: %+v %v", st.Grants, err)
	}
	*clock = clock.Add(2 * time.Hour)
	if err := a.s.SettleGrants(ctx); err != nil || shown() != 1 {
		t.Fatalf("the end of a grant is no alert: %v", err)
	}
	a.grant(b.id, time.Hour, "see")
	a.stopAll()
	if shown() != 1 {
		t.Fatal("what the person stopped is an alert")
	}
}

func TestARefusedStrangerGetsNoLineInTheLog(t *testing.T) {
	t.Parallel()
	_, a, b, _ := sharing(t)
	for _, who := range []string{strings.Repeat("ab", 32), b.id} {
		if err := a.s.NoteRemote(t.Context(), remote.Line{Computer: who, Op: "send", Result: remote.CodeNotAllowed}); err != nil {
			t.Fatal(err)
		}
	}
	if ls, err := a.s.RemoteLog(t.Context()); err != nil || len(ls) != 1 || ls[0].ID != b.id {
		t.Fatalf("%+v %v", ls, err)
	}
}

func TestTheRightToAnswerPromptsIsGivenByNameToAComputerOnly(t *testing.T) {
	t.Parallel()
	clock, a, b, _ := sharing(t)
	may := func(want bool) {
		t.Helper()
		if got, err := a.s.SomebodyMay(t.Context(), remote.Approve); err != nil || got != want {
			t.Fatalf("somebody may approve: %v %v", got, err)
		}
	}
	a.grant(b.id, 0, "see", "write")
	may(false)
	_, text, err := a.s.OfferGrant(t.Context(), GrantAsk{Computer: b.id, May: []string{"approve"}})
	if err != nil || !strings.Contains(text, "read all your sessions and messages here and answer the permission prompts of your agents") ||
		!strings.Contains(text, grantAnswers) || strings.Contains(text, "write as you") {
		t.Fatalf("%v\n%s", err, text)
	}
	a.grant(b.id, time.Hour, "approve")
	a.wantRights("approve brings see, not write", b.id, remote.See, remote.Approve)
	may(true)
	*clock = clock.Add(2 * time.Hour)
	may(false)
	a.s.AskDevice("some hash", "phone")
	code, _, _ := a.s.WaitingDevice("some hash")
	if _, _, err := a.s.OfferGrant(t.Context(), GrantAsk{Code: code, May: []string{"see", "approve"}}); err == nil || !strings.Contains(err.Error(), "phone or tablet") {
		t.Fatalf("a device: %v", err)
	}
}
