package node

import (
	"context"
	"crypto/rand"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/remote"
	"github.com/wallter/a2p2/internal/store"
)

// grantSide is the permissions of one computer, over a store and rooms of its own.
type grantSide struct {
	*GrantBook
	t     *testing.T
	path  string
	id    string
	clock *time.Time
	with  *[]string // the computers that share a room with it
	told  *int      // calls of GrantBookOpts.Changed
}

// sharingBook is a computer that shares a room with other.
func sharingBook(t *testing.T) (a *grantSide, other string) {
	t.Helper()
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	a = &grantSide{t: t, path: filepath.Join(t.TempDir(), "a2p2.db"), id: strings.Repeat("a1", 32), clock: &at, with: new([]string), told: new(int)}
	a.open()
	other = strings.Repeat("b2", 32)
	a.share(other)
	return a, other
}

// open starts the computer, or starts it again.
func (a *grantSide) open() {
	a.t.Helper()
	if a.GrantBook != nil {
		a.o.Store.Close()
	}
	st, err := store.OpenTest(a.path)
	if err != nil {
		a.t.Fatal(err)
	}
	a.t.Cleanup(func() { st.Close() })
	a.GrantBook = NewGrantBook(GrantBookOpts{Store: st, Self: a.id, Now: func() time.Time { return *a.clock }, Rand: func(b []byte) { _, _ = rand.Read(b) },
		Shares:  func(id string) bool { return slices.Contains(*a.with, id) },
		NameOf:  func(string) string { return "" },
		Rooms:   func(context.Context) (map[string]string, error) { return map[string]string{}, nil },
		Changed: func() { *a.told++ }})
}

// share makes these the only computers in the room held here.
func (a *grantSide) share(ids ...string) {
	a.t.Helper()
	ms := []store.RoomMember{{Node: a.id, Member: true, Admitted: true}}
	for _, id := range ids {
		ms = append(ms, store.RoomMember{Node: id, Member: true, Admitted: true})
	}
	if err := a.o.Store.ReplaceMembers(a.t.Context(), "r_"+strings.Repeat("0", 32), ms, *a.clock); err != nil {
		a.t.Fatal(err)
	}
	*a.with = ids
}

func (a *grantSide) give(computer string, lasts time.Duration, may ...string) GrantView {
	a.t.Helper()
	ask := GrantAsk{Computer: computer, May: may, Lasts: lasts}
	until, text, err := a.Offer(a.t.Context(), ask)
	if err != nil {
		a.t.Fatal(err)
	}
	g, err := a.Give(a.t.Context(), ask, until, text)
	if err != nil {
		a.t.Fatal(err)
	}
	return g
}

func (a *grantSide) wantRights(what, computer string, want ...remote.Right) {
	a.t.Helper()
	got, err := a.Rights(a.t.Context(), computer)
	if err != nil || !slices.Equal(got, want) {
		a.t.Fatalf("%s: rights %v %v, want %v", what, got, err, want)
	}
}

func (a *grantSide) entries(es ...ConfigGrant) {
	a.t.Helper()
	if err := a.UseConfig(a.t.Context(), es); err != nil {
		a.t.Fatal(err)
	}
}

func (a *grantSide) stopAll() {
	a.t.Helper()
	if gs, err := a.Stop(a.t.Context(), ""); err != nil || len(gs) != 1 {
		a.t.Fatalf("stopped %v %v", gs, err)
	}
}

func TestSharingARoomGivesAnotherComputerNoRight(t *testing.T) {
	t.Parallel()
	a, other := sharingBook(t)
	a.wantRights("only a shared room", other)
	a.give(other, 0, "see")
	a.wantRights("a grant to see", other, remote.See)
	a.wantRights("another computer", strings.Repeat("ab", 32))
	a.wantRights("the other way round", a.id)
}

func TestAGrantNeedsASharedRoomAFullIDAndKnownRights(t *testing.T) {
	t.Parallel()
	a, other := sharingBook(t)
	a.share()
	see := []string{"see"}
	for what, ask := range map[string]GrantAsk{
		"no shared room":    {Computer: other, May: see},
		"a short id":        {Computer: other[:12], May: see},
		"its own id":        {Computer: a.id, May: see},
		"an unknown right":  {Computer: other, May: []string{"see", "admin"}},
		"write without see": {Computer: other, May: []string{"write"}},
		"no right":          {Computer: other},
	} {
		_, text, err := a.Offer(t.Context(), ask)
		if !errors.As(err, new(*GrantRefusal)) {
			t.Errorf("%s: offered %q, %v", what, text, err)
		}
	}
	a.share(other)
	for _, lasts := range []time.Duration{-time.Hour, GrantMax + time.Hour} {
		if _, _, err := a.Offer(t.Context(), GrantAsk{Computer: other, May: see, Lasts: lasts}); err == nil {
			t.Errorf("a grant for %v was offered", lasts)
		}
	}
}

func TestAGrantSaysInWordsWhatTheOtherComputerCanDo(t *testing.T) {
	t.Parallel()
	a, other := sharingBook(t)
	until, text, err := a.Offer(t.Context(), GrantAsk{Computer: other, May: []string{"write", "see"}})
	if err != nil || !until.Equal(a.clock.Add(GrantDefault).Truncate(time.Millisecond)) {
		t.Fatalf("until %v, %v", until, err)
	}
	for _, w := range []string{other, "can read all your sessions and messages here and write as you until " + until.Format("2 January 2006"),
		"can direct your agents, also those that ask for no permission"} {
		if !strings.Contains(text, w) {
			t.Errorf("the offer lacks %q:\n%s", w, text)
		}
	}
	if _, err := a.Give(t.Context(), GrantAsk{Computer: other, May: []string{"see", "write"}}, until, text+"x"); err == nil {
		t.Error("given with another text than the one shown")
	}
	if _, text, _ := a.Offer(t.Context(), GrantAsk{Computer: other, May: []string{"see"}}); strings.Contains(text, "write as you") || strings.Contains(text, "direct your agents") {
		t.Errorf("only see: %s", text)
	}
}

func TestAnExpiredGrantGivesNothingAlsoWhenTheClockIsSetBack(t *testing.T) {
	t.Parallel()
	a, other := sharingBook(t)
	start := *a.clock
	a.give(other, time.Hour, "see", "write")
	*a.clock = start.Add(time.Hour - time.Second)
	a.wantRights("the last second", other, remote.See, remote.Write)
	*a.clock = start.Add(time.Hour)
	a.wantRights("at its end", other)
	if err := a.Settle(t.Context()); err != nil {
		t.Fatal(err)
	}
	*a.clock = start
	a.wantRights("the clock set back after it ended", other)
	gs, err := a.List(t.Context())
	if err != nil || len(gs) != 1 || gs[0].Why != store.EndedTime {
		t.Fatalf("%+v %v", gs, err)
	}
}

func TestLeavingTheLastSharedRoomEndsAGrantAtOnceAndForGood(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a, other := sharingBook(t)
	a.give(other, 0, "see")
	a.share()
	a.wantRights("removed from the room", other)
	gs, err := a.List(ctx)
	if err != nil || len(gs) != 1 || gs[0].Why != store.EndedNoSharedRoom || !gs[0].Shown() {
		t.Fatalf("%+v %v", gs, err)
	}
}

func TestStopBeatsTheConfigFile(t *testing.T) {
	t.Parallel()
	a, other := sharingBook(t)
	entry := ConfigGrant{Computer: other, May: []remote.Right{remote.See, remote.Write}, Until: a.clock.Add(30 * 24 * time.Hour)}
	a.entries(entry)
	a.wantRights("an entry", other, remote.See, remote.Write)
	a.entries(entry)
	if gs, _ := a.List(t.Context()); len(gs) != 1 {
		t.Fatalf("the same entry at the next start made another grant: %+v", gs)
	}
	a.stopAll()
	a.entries(entry)
	a.wantRights("the entry still in the file", other)
	a.open()
	a.entries(entry)
	a.wantRights("after a restart", other)
	a.entries()
	a.entries(entry)
	a.wantRights("taken out and written again", other)
	changed := entry
	changed.Until = entry.Until.Add(24 * time.Hour)
	a.entries(changed)
	a.wantRights("a changed entry", other, remote.See, remote.Write)
}

func TestAConfigEntryCountsWhileItIsThereAndARoomIsShared(t *testing.T) {
	t.Parallel()
	a, other := sharingBook(t)
	a.share()
	entry := ConfigGrant{Computer: other, May: []remote.Right{remote.See}, Until: a.clock.Add(30 * 24 * time.Hour)}
	a.entries(entry)
	a.wantRights("before a room is shared", other)
	a.share(other)
	a.wantRights("once they share one", other, remote.See)
	a.entries()
	a.wantRights("taken out of the file", other)
	a.entries(entry)
	a.wantRights("put back, never stopped", other, remote.See)
	*a.clock = entry.Until
	a.wantRights("its day is over", other)
	a.entries(entry) // and is no fault
	a.wantRights("its day is over, read again", other)
	if err := a.UseConfig(t.Context(), []ConfigGrant{{Computer: a.id, May: entry.May, Until: entry.Until}}); err == nil {
		t.Error("an entry for this computer itself was taken")
	}
}

func TestANewerGrantTakesThePlaceOfTheOneBefore(t *testing.T) {
	t.Parallel()
	a, other := sharingBook(t)
	entry := ConfigGrant{Computer: other, May: []remote.Right{remote.See, remote.Write}, Until: a.clock.Add(30 * 24 * time.Hour)}
	a.entries(entry)
	a.give(other, time.Hour, "see")
	a.wantRights("less, at a terminal", other, remote.See)
	a.entries(entry)
	a.wantRights("the older entry, read again", other, remote.See)
}

func TestTheLinkHearsWhenTheComputersThatMayAskChange(t *testing.T) {
	t.Parallel()
	a, other := sharingBook(t)
	want := func(what string, n int, ids ...string) {
		t.Helper()
		got, err := a.Computers(t.Context())
		if err != nil || *a.told != n || !slices.Equal(got, ids) && len(got)+len(ids) > 0 {
			t.Fatalf("%s: told %d times, %v %v", what, *a.told, got, err)
		}
	}
	a.give(other, 0, "see")
	want("given", 1, other)
	a.give(other, 0, "see", "write")
	want("more rights, the same computer", 2, other)
	if err := a.Settle(t.Context()); err != nil {
		t.Fatal(err)
	}
	want("nothing new", 2, other)
	a.stopAll()
	want("stopped", 3)
}

func TestARefusedStrangerGetsNoLineInTheLog(t *testing.T) {
	t.Parallel()
	a, other := sharingBook(t)
	for _, who := range []string{strings.Repeat("ab", 32), other} {
		if err := a.Note(t.Context(), remote.Line{Computer: who, Op: "send", Result: remote.CodeNotAllowed}); err != nil {
			t.Fatal(err)
		}
	}
	if ls, err := a.Log(t.Context()); err != nil || len(ls) != 1 || ls[0].ID != other {
		t.Fatalf("%+v %v", ls, err)
	}
}

func TestTheRightToAnswerPromptsIsGivenByNameToAComputerOnly(t *testing.T) {
	t.Parallel()
	a, other := sharingBook(t)
	may := func(want bool) {
		t.Helper()
		if got, err := a.SomebodyMay(t.Context(), remote.Approve); err != nil || got != want {
			t.Fatalf("somebody may approve: %v %v", got, err)
		}
	}
	a.give(other, 0, "see", "write")
	may(false)
	_, text, err := a.Offer(t.Context(), GrantAsk{Computer: other, May: []string{"approve"}})
	if err != nil || !strings.Contains(text, "read all your sessions and messages here and answer the permission prompts of your agents") ||
		!strings.Contains(text, grantAnswers) || strings.Contains(text, "write as you") {
		t.Fatalf("%v\n%s", err, text)
	}
	a.give(other, time.Hour, "approve")
	a.wantRights("approve brings see, not write", other, remote.See, remote.Approve)
	may(true)
	*a.clock = a.clock.Add(2 * time.Hour)
	may(false)
	a.AskDevice("some hash", "phone")
	code, _, _ := a.WaitingDevice("some hash")
	if _, _, err := a.Offer(t.Context(), GrantAsk{Code: code, May: []string{"see", "approve"}}); err == nil || !strings.Contains(err.Error(), "phone or tablet") {
		t.Fatalf("a device: %v", err)
	}
}

func TestAGrantIsRefusedWhenTheSharedRoomIsLostBeforeTheYes(t *testing.T) {
	t.Parallel()
	a, other := sharingBook(t)
	ask := GrantAsk{Computer: other, May: []string{"see"}}
	until, text, err := a.Offer(t.Context(), ask)
	if err != nil {
		t.Fatal(err)
	}
	a.share()
	*a.with = []string{other} // as the look before the store saw it
	if _, err := a.Give(t.Context(), ask, until, text); err == nil {
		t.Fatal("stored without a shared room")
	}
	a.wantRights("none was given", other)
}
