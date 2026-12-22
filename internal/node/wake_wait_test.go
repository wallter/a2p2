package node

import (
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

func TestAWakeWaitReportsOnlyAddressedMailNotYetShownAlsoAtLevelAll(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	ctx := t.Context()
	reader, writer := e.agent("reader"), e.agent("writer")
	for _, level := range []string{store.LevelAddressed, store.LevelAll} {
		e.level(reader, "", level)
		look := func(want int, why string) string {
			t.Helper()
			v, err := e.s.Inbox(ctx, reader, "", InboxOpts{Mark: true, SignalOnly: true, Wake: true})
			if err != nil || v.Unread != want || v.Newest != nil || len(v.Entries) != 0 {
				t.Fatalf("level %s, %s: %d unread, want %d (%+v, %v)", level, why, v.Unread, want, v, err)
			}
			return v.Mark
		}
		e.send(SendInput{Agent: writer, Text: "for the room"})
		look(0, "a room post")
		e.send(SendInput{Agent: writer, Text: "for the reader", To: []string{reader}})
		mark := look(1, "addressed mail")
		if ok, err := e.s.CommitMark(reader, mark); err != nil || !ok {
			t.Fatal(ok, err)
		}
		look(0, "mail already reported")
		e.send(SendInput{Agent: writer, Text: "@everyone read this"})
		look(1, "mail to everyone")
		e.inbox(reader)
		look(0, "mail an inbox call listed, not confirmed")
	}
}

func TestAWakeWaitIsAloneAndGivesWayToAnOrdinaryWait(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	reader := e.agent("reader")
	wait := func(o InboxOpts) chan error {
		o.Mark, o.SignalOnly, o.Wait = true, true, time.Minute
		done := make(chan error, 1)
		go func() { _, err := e.s.Inbox(t.Context(), reader, "", o); done <- err }()
		return done
	}
	refused := func(done chan error, why string) {
		t.Helper()
		select {
		case err := <-done:
			var ue *UserError
			if !errors.As(err, &ue) || ue.CodeOf() != ErrorNotAllowed {
				t.Fatalf("%s: %v", why, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: still waiting", why)
		}
	}
	const n = 8
	all := make(chan error, n)
	for range n {
		d := wait(InboxOpts{Wake: true})
		go func() { all <- <-d }()
	}
	for range n - 1 {
		refused(all, "a second wake wait")
	}
	if !e.s.Listening("reader") {
		t.Fatal("no wake wait was granted")
	}
	wait(InboxOpts{})
	refused(all, "the wake wait after an ordinary one opened")
	refused(wait(InboxOpts{Wake: true}), "a wake wait beside an ordinary one")
}

func TestOnlyARequestInItsOwnNameMakesAnAgentAUser(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	reader := e.agent("reader")
	if e.s.UsesA2P2(t.Context(), "reader") {
		t.Fatal("registering counted as use")
	}
	e.s.MarkActive(reader)
	if !e.s.UsesA2P2(t.Context(), "reader") || e.s.UsesA2P2(t.Context(), "other") {
		t.Fatal("the request did not count, or counted for another label")
	}
	for i := range 3 * maxActiveMarks {
		e.s.MarkActive(e.s.agentID("made-up-"+strconv.Itoa(i), e.s.m.ID))
	}
	if n := len(e.s.board.users); n > maxActiveMarks {
		t.Fatalf("%d labels kept", n)
	}
}
