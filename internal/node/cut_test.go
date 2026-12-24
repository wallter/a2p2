package node

import (
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

// cutPage is a page too small for the long message of a cutEnv.
var cutPage = InboxOpts{MaxBytes: 4000, Ceiling: 4000, Size: func(v InboxView) int {
	n := 10
	for _, x := range v.Entries {
		n += len(x.Text) + 10
	}
	return n
}}

// cutEnv is bob, who got only the start of a long message of alice.
type cutEnv struct {
	*surfEnv
	alice, bob, id string
}

func newCut(t *testing.T) cutEnv {
	t.Helper()
	e := cutEnv{surfEnv: newSurf(t)}
	e.alice, e.bob = e.agent("alice"), e.agent("bob")
	e.id = e.send(SendInput{Agent: e.alice, Text: strings.Repeat("long ", 2000), To: []string{e.bob}}).ID
	if es := e.look(e.bob, cutPage).Entries; len(es) != 1 || es[0].TextCut == 0 {
		t.Fatalf("not one cut entry: %+v", es)
	}
	return e
}

func (e cutEnv) seen(version string) SeenResult {
	e.t.Helper()
	res, err := e.s.Seen(e.t.Context(), e.bob, []store.Read{{Key: e.id, Version: version}})
	if err != nil || len(res) != 1 {
		e.t.Fatalf("%+v %v", res, err)
	}
	return res[0]
}

func (e cutEnv) unread(what string, want int) {
	e.t.Helper()
	if u, err := e.s.Unread(e.t.Context(), e.bob, "", false); err != nil || u.Count != want {
		e.t.Fatalf("%s: %d unread, want %d (%v)", what, u.Count, want, err)
	}
}

func TestNothingMarksAMessageReadOfWhichOnlyTheStartWasGiven(t *testing.T) {
	t.Parallel()
	e := newCut(t)
	ctx := t.Context()
	if r := e.seen(e.id); r.Confirmed || r.Reason != SeenCut {
		t.Fatalf("seen: %+v", r)
	}
	e.unread("seen", 1)
	e.send(SendInput{Agent: e.bob, Text: "answer", ReplyTo: e.id})
	e.unread("a reply", 1)
	if _, err := e.s.Ack(ctx, e.bob, e.id, ""); err == nil || err.Error() != ErrAckCut.Error() {
		t.Fatalf("ack: %v", err)
	}
	if err := e.s.Reported(ctx, e.bob, "", []store.Read{{Key: e.id, Version: e.id}}, false); err != nil {
		t.Fatal(err)
	}
	if v := e.wait(e.bob, WaitOpts{InboxOpts: cutPage, Confirm: true}); v.Unread != 0 {
		t.Fatal("a cut message ends every wait")
	}
	e.unread("the next wait", 1)
}

// The answer of a view may be lost on its way, so only its reader's report
// marks the message read.
func TestAViewThatGivesACutMessageWholeMarksItReadOnlyOnceReported(t *testing.T) {
	t.Parallel()
	for name, view := range map[string]func(e cutEnv) ([]Entry, error){
		"thread":  func(e cutEnv) ([]Entry, error) { return e.s.Thread(e.t.Context(), e.bob, e.id, "") },
		"history": func(e cutEnv) ([]Entry, error) { return e.s.History(e.t.Context(), e.bob, "", "", 10) },
		"search":  func(e cutEnv) ([]Entry, error) { return e.s.Search(e.t.Context(), e.bob, "", "long", "", 10) },
		"view page": func(e cutEnv) ([]Entry, error) {
			es, _, err := e.s.ViewPage(e.t.Context(), e.bob, ViewOpts{Thread: e.id, MaxBytes: MaxInboxBytes,
				Fit: func(es []Entry, _ int) (int, int) { return len(es), 0 }})
			return es, err
		},
		"inbox": func(e cutEnv) ([]Entry, error) { return e.look(e.bob, InboxOpts{}).Entries, nil },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newCut(t)
			es, err := view(e)
			if err != nil || len(es) != 1 {
				t.Fatalf("%+v %v", es, err)
			}
			if name != "inbox" && es[0].Completes != e.id {
				t.Fatalf("the reader is not told what to report: %q", es[0].Completes)
			}
			e.unread("before the report", 1)
			e.send(SendInput{Agent: e.bob, Text: "answer", ReplyTo: e.id})
			e.unread("a reply without a report", 1)
			if r := e.seen(e.id); !r.Confirmed {
				t.Fatalf("%+v", r)
			}
			e.unread("after the report", 0)
			if _, err := e.s.Ack(t.Context(), e.bob, e.id, ""); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAnEditBetweenTheViewAndItsReportStaysUnread(t *testing.T) {
	t.Parallel()
	e := newCut(t)
	if _, err := e.s.Thread(t.Context(), e.bob, e.id, ""); err != nil {
		t.Fatal(err)
	}
	edit := e.send(SendInput{Agent: e.alice, Replaces: e.id, Text: strings.Repeat("other ", 2000)})
	if r := e.seen(edit.ID); r.Confirmed {
		t.Fatalf("a text that nobody was given: %+v", r)
	}
	if r := e.seen(e.id); !r.Confirmed {
		t.Fatalf("the text that was given: %+v", r)
	}
	e.unread("the edit", 1)
	if es := e.look(e.bob, cutPage).Entries; len(es) != 1 || es[0].Version != edit.ID || es[0].TextCut == 0 {
		t.Fatalf("%+v", es)
	}
	es, err := e.s.Thread(t.Context(), e.bob, e.id, "")
	if err != nil || len(es) != 1 || es[0].Completes == "" {
		t.Fatalf("%+v %v", es, err)
	}
	if res, err := e.s.Seen(t.Context(), e.bob, []store.Read{{Key: es[0].Completes, Version: es[0].Version}}); err != nil || !res[0].Confirmed {
		t.Fatalf("%+v %v", res, err)
	}
	e.unread("after the edit was given whole", 0)
}

func TestANoticeThatAWaitPrintedStaysUnreadUntilTheNextWait(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	id := e.send(SendInput{Agent: alice, Text: "one", To: []string{bob}}).ID
	e.read(bob)
	e.send(SendInput{Agent: alice, Replaces: id})
	v := e.wait(bob, WaitOpts{Confirm: true})
	if len(v.Entries) != 1 || v.Entries[0].Kind != EntryWithdrawn {
		t.Fatalf("%+v", v)
	}
	e.printed(bob, v)
	if es := e.inbox(bob); len(es) != 1 {
		t.Fatalf("nobody may have read that wait, but its notice is gone: %+v", es)
	}
	e.wait(bob, WaitOpts{Confirm: true})
	if es := e.inbox(bob); len(es) != 0 {
		t.Fatalf("%+v", es)
	}
}
