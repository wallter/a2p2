package node

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// What listens for an agent's mail.
const (
	ListenWait  = "wait"      // a2p2 wait
	ListenWatch = "watch"     // a2p2 wait --watch
	ListenHook  = "wake_hook" // the hook that wakes an idle session (D195)
	ListenInbox = "inbox"     // an inbox call that waits
)

const (
	ListenerOpen    = "open"
	ListenerEnded   = "ended"
	ListenerUnknown = "unknown" // none seen since this daemon started
)

// Why the last listener ended.
const (
	EndedMail     = "mail"
	EndedTimeUp   = "time_up"
	EndedReplaced = "replaced"
	EndedClosed   = "closed"
)

// listenGap is how long a listener that said it asks again may take to do so
// before it counts as gone.
const listenGap = 10 * time.Second

// ListenOpts describe the listener that a waiting inbox call belongs to. One
// listener makes many calls, since a call waits at most MaxWait.
type ListenOpts struct {
	Kind  string
	Since time.Time // when the listener began, not this call
	Until time.Time // when its own time is up, if known
	Again bool      // it asks again after a call that found nothing
}

// Listener says what listens for an agent's mail on this machine now, or how
// the last one ended. The daemon keeps it in memory only.
type Listener struct {
	State  string `json:"state"`
	Kind   string `json:"kind,omitempty"`
	Since  string `json:"since,omitempty"`
	Others int    `json:"others,omitempty"` // more open listeners than this one
	Ended  string `json:"ended,omitempty"`
	Why    string `json:"why,omitempty"`

	// DaemonSince goes with ListenerUnknown: nothing is known of before.
	DaemonSince string `json:"daemon_since,omitempty"`
}

var listenerNames = map[string]string{ListenWait: "a2p2 wait", ListenWatch: "a2p2 wait --watch", ListenHook: "wake hook", ListenInbox: "inbox wait"}

var endedWords = map[string]string{EndedMail: "mail arrived", EndedTimeUp: "time was up",
	EndedReplaced: "another listener took over", EndedClosed: "connection closed"}

// Text is the one wording of a listener's state, in local time.
func (l Listener) Text() string {
	at := func(s string) string {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return "at an unknown time"
		}
		return t.Local().Format("Jan 02 15:04")
	}
	name := listenerNames[l.Kind]
	if name == "" {
		name = "a listener"
	}
	switch l.State {
	case ListenerOpen:
		text := "open, " + name + " since " + at(l.Since)
		if l.Others > 0 {
			text += fmt.Sprintf(" and %d more", l.Others)
		}
		return text
	case ListenerEnded:
		why := endedWords[l.Why]
		if why == "" {
			why = "reason unknown"
		}
		return "none open, " + name + " ended " + at(l.Ended) + " (" + why + ")"
	}
	return "none seen since the daemon started " + at(l.DaemonSince)
}

type listening struct {
	kind         string
	since, begun time.Time // of the listener, and of its current call
	until        time.Time
}

type endedListener struct {
	listening
	at    time.Time
	why   string
	again bool
}

// openAt reports whether the listener is only between two calls.
func (e endedListener) openAt(now time.Time) bool {
	return e.again && now.Sub(e.at) < listenGap && !e.ranOut(now)
}

// ranOut reports whether the listener's own time was up at t.
func (l listening) ranOut(t time.Time) bool { return !l.until.IsZero() && !t.Before(l.until) }

// before orders open listeners: the oldest is named, but a watcher, which may
// run without the agent, only if there is no other kind.
func (l *listening) before(o *listening) bool {
	if watch := l.kind == ListenWatch; watch != (o.kind == ListenWatch) {
		return !watch
	}
	return l.since.Before(o.since)
}

func (b *AgentBoard) beginListener(label string, o ListenOpts) (end func(why string)) {
	now := time.Now()
	if o.Since.IsZero() || o.Since.After(now) {
		o.Since = now
	}
	l := &listening{o.Kind, o.Since, now, o.Until}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.open[label] == nil {
		b.open[label] = make(map[*listening]bool)
	}
	b.open[label][l] = true
	return func(why string) {
		b.mu.Lock()
		defer b.mu.Unlock()
		delete(b.open[label], l)
		if len(b.open[label]) == 0 {
			delete(b.open, label)
		}
		last, known := b.last[label]
		if known && why == EndedReplaced && last.at.After(l.begun) {
			return // the one that replaced it has ended already
		}
		if !known && len(b.last) >= maxActiveMarks {
			b.dropOldest()
		}
		again := o.Again && (why == EndedTimeUp || why == EndedMail && o.Kind == ListenWatch)
		b.last[label] = endedListener{*l, time.Now(), why, again}
	}
}

func (b *AgentBoard) dropOldest() {
	oldest := ""
	for label, e := range b.last {
		if oldest == "" || e.at.Before(b.last[oldest].at) {
			oldest = label
		}
	}
	delete(b.last, oldest)
}

func (b *AgentBoard) listener(label string) Listener {
	now := time.Now()
	stamp := func(t time.Time) string { return t.UTC().Format(timeFormat) }
	var first *listening
	for l := range b.open[label] {
		if first == nil || l.before(first) {
			first = l
		}
	}
	last, known := b.last[label]
	switch {
	case first != nil:
		return Listener{State: ListenerOpen, Kind: first.kind, Since: stamp(first.since), Others: len(b.open[label]) - 1}
	case b.wakes[label] != nil: // granted, and noted in a moment
		return Listener{State: ListenerOpen, Kind: ListenHook, Since: stamp(now)}
	case !known:
		return Listener{State: ListenerUnknown, DaemonSince: stamp(b.started)}
	case last.openAt(now):
		return Listener{State: ListenerOpen, Kind: last.kind, Since: stamp(last.since)}
	}
	if last.again && last.why == EndedTimeUp && !last.ranOut(last.at.Add(listenGap)) {
		last.why = EndedClosed // it was to ask again and did not
	}
	return Listener{State: ListenerEnded, Kind: last.kind, Since: stamp(last.since), Ended: stamp(last.at), Why: last.why}
}

// Listener reports what listens for a label of this machine.
func (s *Surface) Listener(label string) Listener {
	s.board.mu.Lock()
	defer s.board.mu.Unlock()
	return s.board.listener(label)
}

// Listeners gives the state of each agent that has or had a listener since
// the daemon started, by agent ID, and when that was.
func (s *Surface) Listeners(agents []store.Agent) (map[string]Listener, time.Time) {
	b := s.board
	b.mu.Lock()
	defer b.mu.Unlock()
	out := map[string]Listener{}
	for _, a := range agents {
		if l := b.listener(a.Label); l.State != ListenerUnknown {
			out[a.ID] = l
		}
	}
	return out, b.started
}

// listen notes the listener of one waiting inbox call. The func it returns
// takes the call's result.
func (s *Surface) listen(ctx context.Context, label string, o InboxOpts) func(InboxView, error) {
	l := o.Listen
	switch {
	case o.Wake:
		l.Kind = ListenHook
	case l.Kind == ListenWatch || l.Kind == ListenWait || l.Kind == ListenInbox:
	case o.Mark:
		l.Kind = ListenWait
	default:
		l.Kind = ListenInbox
	}
	// A caller whose own time is up may hang up just before the answer. One
	// that did not say when that is gets some leeway.
	nearly := time.Now().Add(o.Wait - min(time.Second, o.Wait/10))
	end := s.board.beginListener(label, l)
	return func(v InboxView, err error) {
		// A wait on a thread also carries the old unread mail when time is up.
		mail := v.Unread > 0 || v.ThreadNew || v.OtherNew || o.Thread == "" && len(v.Entries) > 0
		switch {
		case errors.Is(context.Cause(ctx), errOtherWait):
			end(EndedReplaced)
		case err == nil && mail:
			end(EndedMail)
		case err == nil, ctx.Err() != nil && (time.Now().After(nearly) || !l.Until.IsZero() && !time.Now().Before(l.Until)):
			end(EndedTimeUp)
		default:
			end(EndedClosed)
		}
	}
}
