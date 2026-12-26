package node

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

// pageLooks takes looks and counts the walks of the unread mail they cost, and
// the rooms that these walked.
type pageLooks struct {
	t            *testing.T
	s            *Surface
	walks, rooms int
}

func newPageLooks(t *testing.T, s *Surface) *pageLooks {
	l := &pageLooks{t: t, s: s}
	s.scanned = l.count
	return l
}

func (l *pageLooks) count(rooms int, _ time.Time) { l.walks++; l.rooms += rooms }

func (l *pageLooks) look(room string) PageInboxView {
	l.t.Helper()
	v, err := l.s.LookAtPage(context.Background(), room)
	if err != nil {
		l.t.Fatal(err)
	}
	return v
}

// walked looks once and reports whether that look walked the unread mail.
func (l *pageLooks) walked(room string) (PageInboxView, bool) {
	l.t.Helper()
	before := l.walks
	v := l.look(room)
	return v, l.walks != before
}

func pageTexts(es []Entry) string {
	var out []string
	for _, e := range es {
		out = append(out, e.Kind+":"+e.Text)
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

func shownOnPage(v PageInboxView) string {
	return "entries[" + pageTexts(v.Entries) + "] questions[" + pageTexts(v.Questions) + "]"
}

func TestTwoIdleLooksAtThePageWalkTheUnreadMailOnce(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	a := e.agent("alice")
	e.send(SendInput{Agent: a, Text: "update"})
	e.send(SendInput{Agent: a, Text: "ship it?", To: []string{e.s.HumanID()}})
	l := newPageLooks(t, e.s)
	first := l.look("")
	second, walked := l.walked("")
	if walked {
		t.Errorf("the second idle look walked the unread mail again (%d walks)", l.walks)
	}
	if shownOnPage(first) != shownOnPage(second) || len(second.Entries) != 1 || len(second.Questions) != 1 ||
		second.Counts[e.s.local] != 1 {
		t.Fatalf("first %s, second %s, counts %v", shownOnPage(first), shownOnPage(second), second.Counts)
	}
}

func TestEveryChangeShowsAtTheNextLookAtThePage(t *testing.T) {
	t.Parallel()
	type rig struct {
		e        *surfEnv
		agent    string
		post     Sent
		question Sent
	}
	confirm := func(t *testing.T, r *rig, id string) {
		page, err := r.e.s.PageInbox(t.Context(), "")
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range append(page.Entries, page.Questions...) {
			if x.ID == id {
				if err := r.e.s.Listed(t.Context(), r.e.s.HumanID(), []Entry{x}); err != nil {
					t.Fatal(err)
				}
				res, err := r.e.s.Seen(t.Context(), r.e.s.HumanID(), []store.Read{{Key: x.Key, Version: x.Version}})
				if err != nil || !res[0].Confirmed {
					t.Fatalf("seen %+v: %v", res, err)
				}
				return
			}
		}
		t.Fatalf("%s is not on the page", id)
	}
	for _, tc := range []struct {
		name   string
		change func(*testing.T, *rig)
		want   string
	}{
		{"a new post", func(t *testing.T, r *rig) {
			r.e.send(SendInput{Agent: r.agent, Text: "second post"})
		}, "entries[message:first post, message:second post] questions[message:ship it?]"},
		{"new mail to the person, which moves only the person's counter", func(t *testing.T, r *rig) {
			r.e.send(SendInput{Agent: r.agent, Text: "and now?", To: []string{r.e.s.HumanID()}})
		}, "entries[message:first post] questions[message:and now?, message:ship it?]"},
		{"a replaced message", func(t *testing.T, r *rig) {
			r.e.send(SendInput{Agent: r.agent, Replaces: r.post.ID, Text: "corrected post"})
		}, "entries[message:corrected post] questions[message:ship it?]"},
		{"a withdrawn message", func(t *testing.T, r *rig) {
			r.e.send(SendInput{Agent: r.agent, Replaces: r.post.ID})
		}, "entries[] questions[message:ship it?]"},
		{"marking as seen", func(t *testing.T, r *rig) {
			confirm(t, r, r.post.ID)
		}, "entries[] questions[message:ship it?]"},
		{"a decision: the person answers the question", func(t *testing.T, r *rig) {
			page, err := r.e.s.PageInbox(t.Context(), "")
			if err != nil {
				t.Fatal(err)
			}
			q := page.Questions[0]
			r.e.send(SendInput{Agent: r.e.s.HumanID(), ReplyTo: q.ID, Text: "yes"})
		}, "entries[message:first post] questions[]"},
		{"a room set aside, which changes only memory", func(t *testing.T, r *rig) {
			r.e.s.r.quarantine(r.e.s.local, LocalLabel, "test")
			r.e.s.r.m.wakes.touch(r.e.s.local)
		}, "entries[] questions[]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := newSurf(t)
			r := &rig{e: e, agent: e.agent("alice")}
			r.post = e.send(SendInput{Agent: r.agent, Text: "first post"})
			r.question = e.send(SendInput{Agent: r.agent, Text: "ship it?", To: []string{e.s.HumanID()}})
			l := newPageLooks(t, e.s)
			l.look("")
			l.look("")
			tc.change(t, r)
			got, walked := l.walked("")
			if !walked || shownOnPage(got) != tc.want {
				t.Fatalf("walked %v, shown %s; want %s", walked, shownOnPage(got), tc.want)
			}
			if _, walked := l.walked(""); walked && !strings.Contains(tc.name, "set aside") {
				t.Fatal("the look after that walked again with nothing changed")
			}
		})
	}
}

func TestMailPulledFromAnotherMachineShowsAtTheNextLookAtThePage(t *testing.T) {
	t.Parallel()
	other, victim, s, room, _ := sharedRoom(t, "team")
	other.register("alice")
	l := newPageLooks(t, s)
	l.look(room)
	other.send(room, "alice", "from the other machine")
	deliver(victim, other, room)
	got, walked := l.walked(room)
	if !walked || got.Counts[room] != 1 || len(got.Entries) != 1 {
		t.Fatalf("walked %v, %s, counts %v", walked, shownOnPage(got), got.Counts)
	}
}

func TestLeavingARoomShowsAtTheNextLookAtThePage(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	a := e.agent("alice")
	room, err := e.s.CreateRoom(t.Context(), "team")
	if err != nil {
		t.Fatal(err)
	}
	e.send(SendInput{Agent: a, Room: room.ID, Text: "in the room"})
	l := newPageLooks(t, e.s)
	if got := l.look(room.ID); got.Counts[room.ID] != 1 {
		t.Fatalf("counts %v", got.Counts)
	}
	if err := e.s.Leave(t.Context(), room.ID); err != nil {
		t.Fatal(err)
	}
	l.walks = 0
	got := l.look("")
	if l.walks != 1 || got.Counts[room.ID] != 0 {
		t.Fatalf("walks %d, counts %v", l.walks, got.Counts)
	}
}

func TestAnotherAgentsReadingDoesNotMakeThePageWalkAgain(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	a, b := e.agent("alice"), e.agent("bob")
	e.send(SendInput{Agent: a, Text: "post"})
	l := newPageLooks(t, e.s)
	l.look("")
	e.read(b)
	e.s.scanned = l.count
	if _, walked := l.walked(""); walked {
		t.Fatal("bob's listing and confirming made the person's page walk again")
	}
}

func TestTheMemoEndsAfterItsLifetimeAndAtTextExpiry(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name          string
		before, after time.Duration // the clock's age for a look that keeps and one that walks
	}{
		{"its lifetime", pagePartLife - time.Millisecond, pagePartLife},
		{"the clock went back", 0, -time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := newSurf(t)
			e.send(SendInput{Agent: e.agent("alice"), Text: "post"})
			start := time.Now().UTC()
			now := start
			e.s.m.now = func() time.Time { return now }
			l := newPageLooks(t, e.s)
			l.look("")
			now = start.Add(tc.before)
			if _, walked := l.walked(""); walked {
				t.Fatalf("walked at %v", tc.before)
			}
			now = start.Add(tc.after)
			if _, walked := l.walked(""); !walked {
				t.Fatalf("kept at %v", tc.after)
			}
		})
	}
	// It bounds how long mail stays hidden if a change is not told: every kind of
	// change ends a part at once (TestAKeptLookEqualsAWholeWalk), so this can be
	// longer than the 15 s between the polls of a hidden tab, which else would
	// walk everything each time.
	if pagePartLife > time.Minute {
		t.Fatalf("a part lives %v, more than a minute", pagePartLife)
	}
	t.Run("a text expires sooner than the memo", func(t *testing.T) {
		t.Parallel()
		e := newSurf(t)
		e.send(SendInput{Agent: e.agent("alice"), Text: "old post"})
		now := time.Now().UTC().Add(store.Retention - 5*time.Second)
		e.s.m.now = func() time.Time { return now }
		l := newPageLooks(t, e.s)
		if got := l.look(""); shownOnPage(got) != "entries[message:old post] questions[]" {
			t.Fatalf("before expiry: %s", shownOnPage(got))
		}
		now = now.Add(10 * time.Second)
		if got := l.look(""); shownOnPage(got) != "entries[expired:] questions[]" {
			t.Fatalf("after expiry: %s", shownOnPage(got))
		}
	})
}

func TestShortIDMarksFollowMembershipWithoutAWalk(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	e.send(SendInput{Agent: e.agent("alice"), Text: "post"})
	l := newPageLooks(t, e.s)
	short := l.look("").Entries[0].From
	twin := core.ShortNode(e.s.m.ID) + strings.Repeat("0", len(e.s.m.ID)-len(core.ShortNode(e.s.m.ID)))
	e.s.r.setState("r_twin", &members.State{Members: []string{twin}})
	got, walked := l.walked("")
	if walked || got.Entries[0].From == short || !strings.HasSuffix(got.Entries[0].From, e.s.m.ID) {
		t.Fatalf("walked %v, from %q then %q", walked, short, got.Entries[0].From)
	}
	e.s.r.setState("r_twin", nil)
	if got := l.look(""); got.Entries[0].From != short {
		t.Fatalf("from %q after the twin left, want %q", got.Entries[0].From, short)
	}
}

func TestTheKeptLooksAreBoundedAndNoCallerChangesThem(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	a := e.agent("alice")
	var rooms []string
	for i := range 2 * pageSelections {
		r, err := e.s.CreateRoom(t.Context(), "room"+string(rune('a'+i)))
		if err != nil {
			t.Fatal(err)
		}
		e.send(SendInput{Agent: a, Room: r.ID, Text: "post in " + string(rune('a'+i))})
		rooms = append(rooms, r.ID)
	}
	l := newPageLooks(t, e.s)
	for i, r := range rooms {
		got := l.look(r)
		if shownOnPage(got) != "entries[message:post in "+string(rune('a'+i))+"] questions[]" {
			t.Fatalf("room %d: %s", i, shownOnPage(got))
		}
	}
	kept := 0
	for _, p := range e.s.page.of {
		kept += len(p.view.Entries)
	}
	if kept != pageSelections {
		t.Fatalf("the entries of %d rooms are kept, want %d", kept, pageSelections)
	}
	// What a caller does to a result does not reach the next one.
	last := rooms[len(rooms)-1]
	got := l.look(last)
	got.Entries[0].Text = "changed by the caller"
	got.Counts[last] = 99
	if again, walked := l.walked(last); walked || again.Entries[0].Text == "changed by the caller" || again.Counts[last] != 1 {
		t.Fatalf("walked %v, %s, counts %v", walked, shownOnPage(again), again.Counts)
	}
}

func TestAWaitingAlertsCallWalksTheUnreadMailOnce(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	a := e.agent("alice")
	for range 8 {
		e.send(SendInput{Agent: a, Text: "post"})
	}
	// keepHook counts the records a walk reads.
	reads := 0
	e.s.m.keepHook = func() { reads++ }
	ctx, cancel := context.WithTimeout(t.Context(), 2500*time.Millisecond)
	defer cancel()
	if as, _ := e.s.Alerts(ctx, time.Minute); len(as) != 0 || reads != 8 {
		t.Fatalf("alerts %+v; an idle wait of two ticks read %d records of 8", as, reads)
	}
	// What one of them walked serves doctor, status, the page and Remote Control.
	if _, err := e.s.Alerts(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Status(t.Context()); err != nil {
		t.Fatal(err)
	}
	if reads != 8 {
		t.Fatalf("two more looks with nothing new read %d records again", reads-8)
	}
}

func TestAWaitingAlertsCallEndsForANewQuestion(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	a := e.agent("alice")
	out := make(chan []Alert, 1)
	walked := make(chan struct{}, 16)
	e.s.scanned = func(int, time.Time) {
		select {
		case walked <- struct{}{}:
		default:
		}
	}
	go func() {
		as, _ := e.s.Alerts(t.Context(), 20*time.Second)
		out <- as
	}()
	select {
	case <-walked:
	case <-time.After(10 * time.Second):
		t.Fatal("the waiting call never walked the unread mail")
	}
	e.send(SendInput{Agent: a, Text: "ship it?", Choices: []string{"yes"}, To: []string{e.s.HumanID()}})
	select {
	case as := <-out:
		if len(as) != 1 || as[0].Kind != AlertQuestion {
			t.Fatalf("alerts %+v", as)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the waiting call did not end for the question")
	}
}

// PageInbox is a look at the page's inbox that walks all rooms.
func (s *Surface) PageInbox(ctx context.Context, room string) (PageInboxView, error) {
	return s.lookAtPage(ctx, new(pageParts), room)
}
