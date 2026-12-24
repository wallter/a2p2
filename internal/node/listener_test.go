package node

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

func ageLast(b *AgentBoard, label string, by time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.last[label]
	e.at = e.at.Add(-by)
	b.last[label] = e
}

func TestTheDaemonSaysWhatListensForAnAgentAndHowTheLastListenerEnded(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	reader, writer := e.agent("reader"), e.agent("writer")
	see := func(why string, want Listener) {
		t.Helper()
		got := e.s.Listener("reader")
		if got.State != want.State || got.Kind != want.Kind || got.Why != want.Why || want.Since != "" && got.Since != want.Since ||
			(got.State == ListenerOpen) != e.s.Listening("reader") || (got.State == ListenerUnknown) != (got.DaemonSince != "") {
			t.Fatalf("%s: %+v, want %+v", why, got, want)
		}
	}
	see("a daemon that has seen none", Listener{State: ListenerUnknown})
	began := time.Now().Add(-time.Hour).UTC()
	since := began.Format(timeFormat)
	for _, x := range []struct {
		name string
		o    WaitOpts
		kind string
	}{
		{"wait", WaitOpts{InboxOpts: InboxOpts{Listen: ListenOpts{Kind: ListenWait, Since: began, Again: true}}}, ListenWait},
		{"watch", WaitOpts{Signal: true, InboxOpts: InboxOpts{Listen: ListenOpts{Kind: ListenWatch, Since: began, Again: true}}}, ListenWatch},
		{"hook", WaitOpts{Hook: true, InboxOpts: InboxOpts{Listen: ListenOpts{Kind: ListenHook, Since: began, Again: true}}}, ListenHook},
		{"inbox", WaitOpts{InboxOpts: InboxOpts{Listen: ListenOpts{Since: began}}}, ListenInbox},
	} {
		start := func(wait time.Duration) (chan error, context.CancelFunc) {
			ctx, cancel := context.WithCancel(t.Context())
			o := x.o
			o.Wait = wait
			done := make(chan error, 1)
			open := e.s.Listener("reader").Others
			go func() {
				var err error
				if x.kind == ListenInbox {
					_, err = e.s.Inbox(ctx, reader, "", o.InboxOpts)
				} else {
					_, err = e.s.WaitMail(ctx, reader, "", o)
				}
				done <- err
			}()
			for end := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
				e.s.board.mu.Lock()
				n := len(e.s.board.open["reader"])
				e.s.board.mu.Unlock()
				if n > open || wait < time.Second {
					return done, cancel
				}
				if time.Now().After(end) {
					t.Fatal(x.name, "never listened")
				}
			}
		}
		done, cancel := start(time.Minute)
		see(x.name+" open", Listener{State: ListenerOpen, Kind: x.kind, Since: since})
		cancel()
		<-done
		see(x.name+" hung up", Listener{State: ListenerEnded, Kind: x.kind, Why: EndedClosed})

		done, cancel = start(20 * time.Millisecond)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		cancel()
		if x.o.Listen.Again {
			see(x.name+" between two calls", Listener{State: ListenerOpen, Kind: x.kind, Since: since})
			ageLast(e.s.board, "reader", listenGap)
			see(x.name+" that did not ask again", Listener{State: ListenerEnded, Kind: x.kind, Why: EndedClosed})
		} else {
			see(x.name+" whose time ran out", Listener{State: ListenerEnded, Kind: x.kind, Why: EndedTimeUp})
		}

		done, cancel = start(time.Minute)
		e.send(SendInput{Agent: writer, Text: "for " + x.name, To: []string{reader}})
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		cancel()
		if x.kind == ListenWatch {
			see("a watch goes on after mail", Listener{State: ListenerOpen, Kind: x.kind, Since: since})
			ageLast(e.s.board, "reader", listenGap)
		}
		see(x.name+" after mail", Listener{State: ListenerEnded, Kind: x.kind, Why: EndedMail})
		for _, m := range e.inbox(reader) {
			if _, err := e.s.Seen(t.Context(), reader, []store.Read{{Key: m.Key, Version: m.Version}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if other := e.s.Listener("writer"); other.State != ListenerUnknown {
		t.Fatalf("another agent: %+v", other)
	}
}

func TestAListenerThatWasReplacedIsNamedSoUntilTheOtherEnds(t *testing.T) {
	t.Parallel()
	b := NewAgentBoard()
	begin := func(label string, o ListenOpts) func(string) error {
		_, end, err := b.begin(t.Context(), label, o, waitScope{})
		if err != nil {
			t.Fatal(err)
		}
		return end
	}
	hook := begin("reader", ListenOpts{Kind: ListenHook, Again: true})
	wait := begin("reader", ListenOpts{Kind: ListenWait})
	if l := b.listener("reader"); l.State != ListenerOpen || l.Others != 1 {
		t.Fatalf("%+v", l)
	}
	wait(EndedMail)
	hook(EndedReplaced)
	if l := b.listener("reader"); l.Kind != ListenWait || l.Why != EndedMail {
		t.Fatalf("the replaced hook hides the wait that ended after it: %+v", l)
	}
	begin("other", ListenOpts{Kind: ListenHook, Again: true})(EndedReplaced)
	if l := b.listener("other"); l.State != ListenerEnded || !strings.Contains(l.Text(), "wake hook ended ") || !strings.Contains(l.Text(), "another listener took over") {
		t.Fatalf("%+v %q", l, l.Text())
	}
	for i := range 2 * maxActiveMarks {
		begin("made-up-"+strconv.Itoa(i), ListenOpts{Kind: ListenWait})(EndedMail)
	}
	if len(b.last) > maxActiveMarks || len(b.open) != 0 {
		t.Fatalf("%d kept, %d open", len(b.last), len(b.open))
	}
}

func TestAListenerWhoseOwnTimeIsUpIsNotTakenForOneThatAsksAgainOrHungUp(t *testing.T) {
	t.Parallel()
	b := NewAgentBoard()
	now := time.Now()
	for label, until := range map[string]time.Time{"done": now.Add(-time.Second), "between": now.Add(time.Hour)} {
		_, end, err := b.begin(t.Context(), label, ListenOpts{Kind: ListenWait, Until: until, Again: true}, waitScope{})
		if err != nil {
			t.Fatal(err)
		}
		end(EndedTimeUp)
	}
	if l := b.listener("done"); l.State != ListenerEnded || l.Why != EndedTimeUp {
		t.Errorf("%+v", l)
	}
	if l := b.listener("between"); l.State != ListenerOpen {
		t.Errorf("%+v", l)
	}
	ageLast(b, "between", listenGap)
	if l := b.listener("between"); l.State != ListenerEnded || l.Why != EndedClosed {
		t.Errorf("%+v", l)
	}
	e := newSurf(t)
	for why, until := range map[string]time.Time{EndedTimeUp: now, EndedClosed: now.Add(time.Hour)} {
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		_, err := e.s.Inbox(ctx, e.agent("reader"), "", InboxOpts{Wait: time.Minute, Listen: ListenOpts{Until: until}})
		cancel()
		if l := e.s.Listener("reader"); err == nil || l.Why != why {
			t.Errorf("a caller hung up: %+v, want %s (%v)", l, why, err)
		}
	}
}

func TestTheDaemonForgetsTheOldestReportsBeforeItKeepsTooMany(t *testing.T) {
	t.Parallel()
	b := NewAgentBoard()
	reads := make([]store.Read, MaxSignalled)
	for i := range reads {
		reads[i] = store.Read{Key: strconv.Itoa(i), Version: "v"}
	}
	for i := range 2 * maxActiveMarks {
		label := "made-up-" + strconv.Itoa(i)
		b.printed(label)
		b.signal(label, reads[:1+i%len(reads)])
	}
	b.signal("nothing", nil)
	last := "made-up-" + strconv.Itoa(2*maxActiveMarks-1)
	if n := b.toldSize(); n > maxToldAll || len(b.signalled(last)) == 0 || len(b.signalled("made-up-0")) != 0 || len(b.signalled("nothing")) != 0 {
		t.Fatalf("%d signalled versions kept, %d of the last label", n, len(b.signalled(last)))
	}
	if _, ok := b.printAt[last]; !ok || len(b.printAt) > maxActiveMarks {
		t.Fatalf("%d print times kept, the last %v", len(b.printAt), ok)
	}
}
