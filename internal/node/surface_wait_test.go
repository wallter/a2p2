package node

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

func TestAWaitTakesABurstTogetherAndASteadyTalkEndsItInTheEnd(t *testing.T) {
	t.Parallel()
	for _, x := range []struct {
		name   string
		every  time.Duration
		n      int
		signal bool
		took   time.Duration // after the first message
		got    int
	}{
		{"burst", time.Second, 3, false, 4 * time.Second, 3},
		{"steady", time.Second, 30, false, settleCap * 2 * time.Second, 11},
		{"signal", time.Second, 3, true, 4 * time.Second, 3},
	} {
		t.Run(x.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newSurf(t)
				alice, bob := e.agent("alice"), e.agent("bob")
				start := time.Now()
				go func() {
					for i := range x.n {
						time.Sleep(x.every)
						e.send(SendInput{Agent: alice, Text: strings.Repeat("x", i+1), To: []string{bob}})
					}
				}()
				v := e.wait(bob, WaitOpts{InboxOpts: InboxOpts{Wait: time.Minute}, Settle: 2 * time.Second, Signal: x.signal})
				if took := time.Since(start) - x.every; took != x.took || v.Unread < x.got-1 || v.Unread > x.got {
					t.Fatalf("%d messages after %v, want %d after %v", v.Unread, took, x.got, x.took)
				}
				if x.signal != (len(v.Entries) == 0) || x.signal != (len(v.Signal) > 0) {
					t.Fatalf("signal %v: %+v", x.signal, v)
				}
				time.Sleep(time.Minute) // the sender ends
			})
		})
	}
}

func TestTheNextWaitMarksSeenWhatTheLastOnePrinted(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	ctx := t.Context()
	alice, bob := e.agent("alice"), e.agent("bob")
	send := func(text string) string {
		return e.send(SendInput{Agent: alice, Text: text, To: []string{bob}}).ID
	}
	hook := func(want int) {
		t.Helper()
		if u, err := e.s.HookUnread(ctx, bob, "", true); err != nil || u.Count != want {
			t.Fatalf("a hook announces %+v (%v), want %d", u, err, want)
		}
	}
	one := send("one")
	hook(1)
	v := e.wait(bob, WaitOpts{Confirm: true})
	if v.Unread != 1 || v.Entries[0].ID != one {
		t.Fatalf("%+v", v)
	}
	if again := e.wait(bob, WaitOpts{Confirm: true}); again.Unread != 1 {
		t.Fatal("an answer that never reached the agent must come again")
	}
	e.printed(bob, v)
	hook(0)
	if v := e.wait(bob, WaitOpts{}); v.Unread != 0 {
		t.Fatalf("printed twice: %+v", v)
	}
	if es := e.look(bob, InboxOpts{}).Entries; len(es) != 1 || es[0].ID != one {
		t.Fatalf("an inbox read leaves out what a wait printed: %+v", es)
	}
	two := send("two")
	hook(1)
	v = e.wait(bob, WaitOpts{Confirm: true})
	if v.Unread != 1 || v.Entries[0].ID != two {
		t.Fatalf("%+v", v)
	}
	if es := e.look(bob, InboxOpts{}).Entries; len(es) != 1 || es[0].ID != two {
		t.Fatalf("the next wait did not mark the first message seen: %+v", es)
	}

	// An edit of printed mail is new mail.
	e.printed(bob, v)
	e.send(SendInput{Agent: alice, Replaces: two, Text: "two, corrected"})
	hook(1)
	if v := e.wait(bob, WaitOpts{Confirm: true}); v.Unread != 1 || v.Entries[0].Text != "two, corrected" {
		t.Fatalf("%+v", v)
	}
}

func TestHooksAnnouncePrintedMailAgainOnceNoWaitCameForLong(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	e.send(SendInput{Agent: alice, Text: "one", To: []string{bob}})
	e.printed(bob, e.wait(bob, WaitOpts{}))
	count := func() int {
		u, err := e.s.HookUnread(t.Context(), bob, "", true)
		if err != nil {
			t.Fatal(err)
		}
		return u.Count
	}
	if n := count(); n != 0 {
		t.Fatalf("%d right after", n)
	}
	e.s.board.mu.Lock()
	e.s.board.printAt["bob"] = time.Now().Add(-hookSilence)
	e.s.board.mu.Unlock()
	if n := count(); n != 1 {
		t.Fatalf("%d after %v", n, hookSilence)
	}
}

func TestAMessageShownCutStaysUnreadUntilAReadGivesItWhole(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	ctx := t.Context()
	alice, bob := e.agent("alice"), e.agent("bob")
	id := e.send(SendInput{Agent: alice, Text: strings.Repeat("long ", 2000), To: []string{bob}}).ID
	o := InboxOpts{MaxBytes: 4000, Ceiling: 4000, Size: func(v InboxView) int {
		n := 10
		for _, x := range v.Entries {
			n += len(x.Text) + 10
		}
		return n
	}}
	v := e.wait(bob, WaitOpts{InboxOpts: o})
	if len(v.Entries) != 1 || len(v.Entries[0].Text) >= 10000 {
		t.Fatalf("not one cut entry: %+v", v)
	}
	if v := e.wait(bob, WaitOpts{InboxOpts: o, Confirm: true}); v.Unread != 0 {
		t.Fatal("a cut message ends every wait")
	}
	if n := len(e.look(bob, o).Entries); n != 1 {
		t.Fatalf("%d entries unread after a cut page, want 1", n)
	}
	if es, err := e.s.Thread(ctx, bob, id, ""); err != nil || len(es) != 1 {
		t.Fatalf("%+v %v", es, err)
	}
	if n := len(e.look(bob, o).Entries); n != 0 {
		t.Fatal("still unread after a view gave it whole")
	}
}

func TestANewerWaitOfAnAgentEndsTheOlderOneForTheSameMail(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	bob := e.agent("bob")
	since := time.Now().Add(-time.Hour)
	type res struct {
		v   WaitView
		err error
	}
	start := func(n int, from ...string) <-chan res {
		ch := make(chan res, 1)
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		go func() {
			v, err := e.s.WaitMail(ctx, bob, "", WaitOpts{InboxOpts: InboxOpts{From: from, Wait: time.Minute,
				Listen: ListenOpts{Kind: ListenWait, Since: since.Add(time.Duration(n) * time.Second)}}})
			ch <- res{v, err}
		}()
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
			e.s.board.mu.Lock()
			found := len(ch) > 0
			for _, l := range e.s.board.open["bob"] {
				found = found || l.since.Equal(since.Add(time.Duration(n)*time.Second))
			}
			e.s.board.mu.Unlock()
			if found {
				return ch
			}
			if time.Now().After(end) {
				t.Fatal("the wait never opened")
			}
		}
	}
	first := start(1)
	other := start(2, "alice")
	second := start(3)
	if r := <-first; r.err != nil || !r.v.Replaced {
		t.Fatalf("the older wait: %+v", r)
	}
	if r := <-start(1); r.err != nil || !r.v.Replaced {
		t.Fatalf("the older wait asks again: %+v", r)
	}
	select {
	case r := <-other:
		t.Fatalf("a wait with another filter ended: %+v", r)
	case r := <-second:
		t.Fatalf("the newer wait ended: %+v", r)
	case <-time.After(20 * time.Millisecond):
	}
}

func TestWhichMailWakesAnAgent(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	ctx := t.Context()
	now := time.Now()
	e.now = func() time.Time { return now }
	e.restart()
	alice, bob, quiet, busy := e.agent("alice"), e.agent("bob"), e.agent("quiet"), e.agent("busy")
	e.level(busy, "", store.LevelAll)
	e.send(SendInput{Agent: bob, Text: "I work here"})
	for _, a := range []string{bob, quiet, busy} {
		e.read(a)
	}
	check := func(what string, in SendInput, want map[string]bool) {
		t.Helper()
		in.Agent = alice
		e.send(in)
		for a, wakes := range want {
			if v := e.wait(a, WaitOpts{Signal: true}); (v.Unread > 0) != wakes {
				t.Errorf("%s: %s woken %v, want %v", what, a, !wakes, wakes)
			}
			if u, err := e.s.HookUnread(ctx, a, "", true); err != nil || (u.Count > 0) != wakes {
				t.Errorf("%s: the hook of %s announces %d (%v), want %v", what, a, u.Count, err, wakes)
			}
			e.read(a)
		}
	}
	check("a post to the room", SendInput{Text: "news"}, map[string]bool{bob: false, quiet: false, busy: true})
	check("@everyone", SendInput{Text: "@everyone stop"}, map[string]bool{bob: true, quiet: false, busy: true})
	check("named", SendInput{Text: "you", To: []string{quiet}}, map[string]bool{bob: false, quiet: true, busy: false})
	check("FYI", SendInput{Text: "FYI: done", To: []string{quiet, busy}}, map[string]bool{quiet: false, busy: false})

	e.send(SendInput{Agent: alice, Text: "@everyone later"})
	if es := e.look(quiet, InboxOpts{}).Entries; len(es) != 1 {
		t.Fatalf("the next read of one that is not woken: %+v", es)
	}
	now = now.Add(IdleAfter + time.Minute)
	check("@everyone after days without a word", SendInput{Text: "@everyone again"}, map[string]bool{bob: false})
}

func TestMailIsSignalledOnceUntilItIsRead(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	ctx := t.Context()
	alice, bob := e.agent("alice"), e.agent("bob")
	o := WaitOpts{Signal: true}
	e.send(SendInput{Agent: alice, Text: "one", To: []string{bob}})
	v := e.wait(bob, o)
	if len(v.Signal) != 1 || len(e.wait(bob, o).Signal) != 1 {
		t.Fatalf("a signal nobody took must come again: %+v", v)
	}
	if err := e.s.Reported(ctx, bob, v.Signal, true); err != nil {
		t.Fatal(err)
	}
	if v := e.wait(bob, o); v.Unread != 0 {
		t.Fatalf("signalled twice: %+v", v)
	}
	if u, err := e.s.HookUnread(ctx, bob, "", true); err != nil || u.Count != 1 {
		t.Fatalf("a hook still names mail that was only signalled: %+v %v", u, err)
	}
	two := e.send(SendInput{Agent: alice, Text: "two", To: []string{bob}})
	if v := e.wait(bob, o); len(v.Signal) != 1 || v.Signal[0].Key != two.ID {
		t.Fatalf("%+v", v)
	}
	if n := len(e.read(bob)); n != 2 {
		t.Fatalf("read %d, want both", n)
	}
	if n := len(e.s.board.told); n != 0 {
		t.Fatalf("%d labels kept after the read", n)
	}
}

func TestAWakeHookWakesOnlyForAddressedMailThatNoReadHasShown(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	e.level(bob, "", store.LevelAll)
	o := WaitOpts{Hook: true, Signal: true, InboxOpts: InboxOpts{Listen: ListenOpts{Kind: ListenHook}}}
	e.send(SendInput{Agent: alice, Text: "to the room"})
	if v := e.wait(bob, o); v.Unread != 0 {
		t.Fatalf("a room-wide post: %+v", v)
	}
	e.send(SendInput{Agent: alice, Text: "to you", To: []string{bob}})
	if v := e.wait(bob, o); v.Unread != 1 {
		t.Fatalf("%+v", v)
	}
	e.look(bob, InboxOpts{})
	if v := e.wait(bob, o); v.Unread != 0 {
		t.Fatalf("a read has shown it: %+v", v)
	}
	_, end, err := e.s.board.begin(t.Context(), "bob", ListenOpts{Kind: ListenWait}, waitScope{})
	if err != nil {
		t.Fatal(err)
	}
	defer end(EndedClosed)
	if _, err := e.s.WaitMail(t.Context(), bob, "", o); !errors.Is(err, errOtherWait) {
		t.Fatalf("beside another wait: %v", err)
	}
}
