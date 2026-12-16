package node

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// The reading round (D-reading): every view orders messages by (created,
// author, position), so one author's messages of one millisecond come in
// the order written; skipped history pages; every read that showed text
// lets the agent report it handled.

func ids(es []Entry) []string {
	var out []string
	for _, e := range es {
		out = append(out, e.ID)
	}
	return out
}

// [D4, D10, U3] Messages written in the same millisecond keep their
// author's order in history, recent, skipped and thread reads, and the
// order does not change between reads.
func TestMessagesOfOneMillisecondKeepTheOrderWrittenInEveryView(t *testing.T) {
	ctx := context.Background()
	e := newSurf(t)
	at := time.Now().Truncate(time.Millisecond)
	e.now = func() time.Time { return at }
	e.restart()
	alice, bob, carol := e.agent("alice"), e.agent("bob"), e.agent("carol")
	e.level(carol, "", store.LevelNone)
	root := e.send(SendInput{Agent: alice, Text: "root"})
	want := []string{root.ID}
	for i := 0; i < 12; i++ { // two agents of one machine, interleaved
		from := []string{alice, bob}[i%2]
		want = append(want, e.send(SendInput{Agent: from, Text: fmt.Sprint("m", i), ReplyTo: root.ID, To: []string{Everyone}}).ID)
	}
	for round := 0; round < 3; round++ {
		hist, err := e.s.History(ctx, "", "", "", 0)
		if err != nil || !slices.Equal(ids(hist), want) {
			t.Fatalf("history %v %v, want %v", ids(hist), err, want)
		}
		th, err := e.s.Thread(ctx, carol, root.ID, "")
		if err != nil || !slices.Equal(ids(th), want) {
			t.Fatalf("thread %v %v, want %v", ids(th), err, want)
		}
		sk, err := e.s.Skipped(ctx, carol, "", "", 0)
		if err != nil || !slices.Equal(ids(sk), want) {
			t.Fatalf("skipped %v %v, want %v", ids(sk), err, want)
		}
	}
}

// [D7, U3] A message whose text never arrived, held as a header while a
// level kept it out, is still accounted for when retention runs out:
// skipped lists it as expired, after the level is raised too.
func TestSkippedListsAHeaderWhoseTextNeverArrivedAsExpired(t *testing.T) {
	e := newSurf(t)
	e.agent("alice")
	bob := e.agent("bob")
	e.level(bob, "", store.LevelNone)
	id := putHeaderOnly(t, e, time.Now().Add(-store.Retention-time.Hour))
	e.level(bob, "", store.LevelAll)
	sk := e.skipped(bob)
	if len(sk) != 1 || sk[0].ID != id || sk[0].Kind != EntryExpired {
		t.Fatalf("skipped %+v, want %s as expired", sk, id)
	}
	if got := e.read(bob); len(got) != 0 {
		t.Fatalf("inbox %+v", got)
	}
}

// [D3, D9, U1] Seen needs a receipt of a full inbox listing: an id from
// peek, recent, skipped or a thread is refused. A message listed at all
// and confirmed after a switch to none is confirmed, is not skipped, and
// later replace and withdraw notices reach the agent.
func TestSeenNeedsAnInboxReceiptThatSurvivesALevelChange(t *testing.T) {
	ctx := context.Background()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	m := e.send(SendInput{Agent: alice, Text: "to bob", To: []string{bob}})
	seen := func() bool {
		t.Helper()
		res, err := e.s.Seen(ctx, bob, []store.Read{{Key: m.ID, Version: m.ID}})
		if err != nil {
			t.Fatal(err)
		}
		return res[0].Confirmed
	}
	if u, err := e.s.Unread(ctx, bob, "", true); err != nil || len(u.First) != 1 {
		t.Fatalf("peek %+v %v", u, err)
	}
	if _, err := e.s.Thread(ctx, bob, m.ID, ""); err != nil {
		t.Fatal(err)
	}
	if seen() {
		t.Fatal("confirmed an id only peek and a thread showed")
	}
	if _, err := e.s.Inbox(ctx, bob, "", InboxOpts{}); err != nil {
		t.Fatal(err)
	}
	e.level(bob, "", store.LevelNone)
	if !seen() {
		t.Fatal("a listed message was refused after a level change")
	}
	e.level(bob, "", store.LevelAll)
	if sk := e.skipped(bob); len(sk) != 0 {
		t.Fatalf("a confirmed message is skipped: %+v", sk)
	}
	e.send(SendInput{Agent: alice, Replaces: m.ID, Text: "to bob, edited"})
	e.send(SendInput{Agent: alice, Replaces: m.ID})
	var kinds []string
	for _, x := range e.read(bob) {
		kinds = append(kinds, x.Kind)
	}
	if !slices.Equal(kinds, []string{EntryWithdrawn}) && !slices.Equal(kinds, []string{EntryReplaced, EntryWithdrawn}) {
		t.Fatalf("notices %v", kinds)
	}
}

// [U4] peek for one room counts and takes first lines from that room only,
// so a quiet room's lines are not crowded out by a busy one.
func TestPeekForOneRoomTakesItsFirstLinesBeforeTheCap(t *testing.T) {
	ctx := context.Background()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	if _, err := e.s.CreateRoom(ctx, "team"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxFirstLines+2; i++ {
		e.send(SendInput{Agent: alice, Text: fmt.Sprint("local ", i)})
	}
	e.send(SendInput{Agent: alice, Room: "team", Text: "team news"})
	u, err := e.s.Unread(ctx, bob, "team", true)
	if err != nil || u.Count != 1 || len(u.Rooms) != 1 || len(u.First) != 1 || u.First[0].Line != "team news" {
		t.Fatalf("peek at team: %+v %v", u, err)
	}
	if _, err := e.s.Unread(ctx, bob, "nowhere", true); !isUser(err) {
		t.Fatalf("peek at an unknown room: %v", err)
	}
}

// [U3] Skipped history pages with before, so an agent away at level none
// through more than one page reads all of it; recent marks which entries
// a level kept out, and the pages are the ones the CLI and the tool use.
func TestSkippedHistoryPagesThroughEverythingALevelKeptOut(t *testing.T) {
	ctx := context.Background()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	e.level(bob, "", store.LevelNone)
	var want []string
	for i := 0; i < MaxHistory+7; i++ {
		want = append(want, e.send(SendInput{Agent: alice, Text: fmt.Sprint("m", i), To: []string{bob}}).ID)
	}
	e.level(bob, "", store.LevelAll)
	e.restart()
	var got []string
	before := ""
	for {
		page, err := e.s.Skipped(ctx, bob, "", before, 200)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		got = append(ids(page), got...)
		before = page[0].ID
	}
	if !slices.Equal(got, want) {
		t.Fatalf("paged %d skipped, want %d (first %v)", len(got), len(want), got[:min(3, len(got))])
	}
	recent, err := e.s.History(ctx, bob, "", "", 3)
	if err != nil || len(recent) != 3 || !recent[0].Skipped || !recent[2].Skipped {
		t.Fatalf("recent %+v %v", recent, err)
	}
	other := e.agent("carol")
	if recent, err := e.s.History(ctx, other, "", "", 3); err != nil || recent[0].Skipped {
		t.Fatalf("carol's recent marks skipped: %+v %v", recent, err)
	}
	if got := e.read(bob); len(got) != 0 {
		t.Fatalf("paging skipped put %d in the inbox", len(got))
	}
}

// [D109] Search is history filtered to text: a case-insensitive substring
// of the text shown, the newest limit of the matches, oldest first as
// history prints, in one room or in every room. It marks nothing seen.
func TestSearchFindsTheMessagesWhoseTextHoldsTheWordAndMarksNothingSeen(t *testing.T) {
	ctx := context.Background()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	if _, err := e.s.CreateRoom(ctx, "team"); err != nil {
		t.Fatal(err)
	}
	first := e.send(SendInput{Agent: alice, Text: "the Unicorn report", Room: "team", To: []string{bob}}).ID
	_ = e.send(SendInput{Agent: alice, Text: "a plain note", Room: "team", To: []string{bob}}).ID
	second := e.send(SendInput{Agent: alice, Text: "another UNICORN again", Room: "team", To: []string{bob}}).ID
	third := e.send(SendInput{Agent: alice, Text: "Unicorn in the local room"}).ID
	if got := e.inbox(bob); len(got) != 4 {
		t.Fatalf("bob's inbox = %+v", got)
	}
	// every room, case-insensitive, oldest first
	es, err := e.s.Search(ctx, "", "", "unicorn", "", 0)
	if err != nil || !slices.Equal(ids(es), []string{first, second, third}) {
		t.Fatalf("search: %+v %v", ids(es), err)
	}
	// one room only
	if es, err = e.s.Search(ctx, "", "team", "unicorn", "", 0); err != nil || !slices.Equal(ids(es), []string{first, second}) {
		t.Fatalf("search in team: %+v %v", ids(es), err)
	}
	// the newest limit of the matches
	if es, err = e.s.Search(ctx, "", "", "unicorn", "", 1); err != nil || !slices.Equal(ids(es), []string{third}) {
		t.Fatalf("search limited: %+v %v", ids(es), err)
	}
	// no match is an empty answer, not an error
	if es, err = e.s.Search(ctx, "", "", "zebra", "", 0); err != nil || len(es) != 0 {
		t.Fatalf("search for zebra: %+v %v", es, err)
	}
	// nothing was marked seen: bob's inbox still holds the messages
	if got := e.inbox(bob); len(got) != 4 {
		t.Fatalf("search marked seen: inbox = %+v", got)
	}
}

// [D109] A search of every room marks shown only the entries of the page
// it returns: an older match of another room that the limit left out is
// not shown, so the agent cannot fetch its files by hash.
func TestASearchOfEveryRoomMarksShownOnlyWhatItReturns(t *testing.T) {
	ctx := context.Background()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	team, err := e.s.CreateRoom(ctx, "team")
	if err != nil {
		t.Fatal(err)
	}
	older := e.send(SendInput{Agent: alice, Text: "unicorn plans", Room: "team", To: []string{bob}}).ID
	newer := e.send(SendInput{Agent: alice, Text: "unicorn here", To: []string{bob}}).ID
	local, err := e.s.ResolveRoom(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	shown := func(room, id string) bool {
		t.Helper()
		var ok bool
		if err := e.s.m.view(ctx, room, func(v *roomView) error {
			var err error
			ok, err = v.rd.ShownText("bob", room, id)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	es, err := e.s.Search(ctx, bob, "", "unicorn", "", 1)
	if err != nil || !slices.Equal(ids(es), []string{newer}) {
		t.Fatalf("search: %v %v", ids(es), err)
	}
	if !shown(local, newer) || shown(team.ID, older) {
		t.Fatalf("shown: newer %v, older %v", shown(local, newer), shown(team.ID, older))
	}
}

func TestSearchAndEarlierUseTheSameVisibleHistory(t *testing.T) {
	e := newSurf(t)
	now := time.Now().Truncate(time.Millisecond)
	e.now = func() time.Time { return now }
	e.restart()
	ctx := t.Context()
	alice := e.agent("alice")
	team, err := e.s.CreateRoom(ctx, "team")
	if err != nil {
		t.Fatal(err)
	}
	for _, room := range []string{e.s.LocalRoom(), team.ID} {
		root := e.send(SendInput{Agent: alice, Room: room, Text: "obsolete"})
		e.send(SendInput{Agent: alice, Room: room, Replaces: root.ID, Text: "current"})
		gone := e.send(SendInput{Agent: alice, Room: room, Text: "obsolete"})
		e.send(SendInput{Agent: alice, Room: room, Replaces: gone.ID})
		for i := range 5 {
			e.send(SendInput{Agent: alice, Room: room, ReplyTo: root.ID, Text: fmt.Sprintf("current %d", i)})
		}
	}
	now = now.Add(time.Minute)
	bob := e.agent("bob")
	for room, want := range map[string]int{"": 12, "team": 6, team.ID: 6, "local": 6} {
		v, err := e.s.Inbox(ctx, bob, room, InboxOpts{})
		if err != nil || len(v.Entries) != 0 || v.Earlier != want {
			t.Fatalf("room %q: %d unread, %d earlier, want %d earlier: %v", room, len(v.Entries), v.Earlier, want, err)
		}
	}
	if old, err := e.s.Search(ctx, "", "", "obsolete", "", 1); err != nil || len(old) != 0 {
		t.Fatalf("obsolete matches: %v, %v", ids(old), err)
	}
	var all []Entry
	for _, room := range []string{"local", "team"} {
		es, err := e.s.History(ctx, "", room, "", MaxHistory)
		if err != nil || len(es) != 6 {
			t.Fatalf("history of %s: %d, %v", room, len(es), err)
		}
		all = append(all, es...)
	}
	sortEntries(all)
	for n := 1; n <= len(all); n++ {
		got, err := e.s.Search(ctx, "", "", "CURRENT", "", n)
		want := all[len(all)-n:]
		if err != nil || !slices.Equal(ids(got), ids(want)) {
			t.Fatalf("limit %d: %v, want %v, %v", n, ids(got), ids(want), err)
		}
		for i, x := range got {
			if x.RoomLabel != want[i].RoomLabel || x.ParentLine != want[i].ParentLine || x.Version != want[i].Version {
				t.Fatalf("limit %d: mismatch for %s", n, x.ID)
			}
		}
	}
}

func BenchmarkHistoryAcrossRooms(b *testing.B) {
	e := newSurf(b)
	ctx := b.Context()
	alice := e.agent("alice")
	for i := range 16 {
		r, err := e.s.CreateRoom(ctx, fmt.Sprintf("room%d", i))
		if err != nil {
			b.Fatal(err)
		}
		for range 8 {
			e.send(SendInput{Agent: alice, Room: r.ID, Text: "progress report"})
		}
	}
	bob := e.agent("bob")
	for _, query := range []string{"report", "absent"} {
		b.Run(query, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				es, err := e.s.Search(ctx, "", "", query, "", 5)
				if err != nil || query == "report" && len(es) != 5 || query == "absent" && len(es) != 0 {
					b.Fatalf("search: %d, %v", len(es), err)
				}
			}
		})
	}
	b.Run("earlier", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if got, _ := e.s.earlierMessages(ctx, bob, ""); got != 128 {
				b.Fatalf("earlier: %d", got)
			}
		}
	})
}

// A small result limit must not turn a long search into one read per
// message. A replacement may be the only match or remove an older match.
func TestSparseHistorySearchFollowsEditsAcrossBatches(t *testing.T) {
	e := newSurf(t)
	now := time.Now().Truncate(time.Millisecond)
	e.now = func() time.Time { return now }
	e.restart()
	alice := e.agent("alice")
	old := e.send(SendInput{Agent: alice, Text: "original"})
	e.send(SendInput{Agent: alice, Replaces: old.ID, Text: "Needle"})
	for range 3 * walkBatch {
		e.send(SendInput{Agent: alice, Text: "unrelated"})
	}
	recent := e.send(SendInput{Agent: alice, Text: "needle"})
	e.send(SendInput{Agent: alice, Replaces: recent.ID, Text: "retracted"})
	ctx := t.Context()
	es, err := e.s.Search(ctx, "", "local", "NEEDLE", "", 1)
	if err != nil || len(es) != 1 || es[0].ID != old.ID || es[0].Text != "Needle" || !es[0].Edited {
		t.Fatalf("search: %v, %v", es, err)
	}
	if err := e.s.m.view(ctx, e.s.LocalRoom(), func(v *roomView) error {
		before := len(v.byID)
		n, err := v.walkHistory(store.Place{}, 1, "absent", nil)
		if err != nil || n != 0 {
			t.Fatalf("empty search: %d, %v", n, err)
		}
		if kept := len(v.byID) - before; kept > 4 {
			t.Fatalf("kept %d records for two edited messages", kept)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func BenchmarkSparseHistorySearch(b *testing.B) {
	e := newSurf(b)
	alice := e.agent("alice")
	e.send(SendInput{Agent: alice, Text: "oldest"})
	for range 511 {
		e.send(SendInput{Agent: alice, Text: "unrelated"})
	}
	e.send(SendInput{Agent: alice, Text: "latest"})
	for _, query := range []string{"latest", "oldest", "absent"} {
		b.Run(query, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				es, err := e.s.Search(b.Context(), "", "local", query, "", 1)
				if err != nil || query == "absent" && len(es) != 0 || query != "absent" && (len(es) != 1 || es[0].Text != query) {
					b.Fatalf("search: %v, %v", es, err)
				}
			}
		})
	}
}
