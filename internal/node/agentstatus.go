package node

import (
	"context"
	"slices"
	"sync"
	"time"
)

// AgentBoard is the daemon's one record of what listens for the mail of each
// local agent. It is kept in memory only and outlives a Surface.
type AgentBoard struct {
	mu      sync.Mutex
	started time.Time                // with the daemon: nothing is known of before
	open    map[string][]*listening  // the open listeners of a label
	last    map[string]endedListener // how the last one of a label ended
}

func NewAgentBoard() *AgentBoard {
	return &AgentBoard{started: time.Now(), open: make(map[string][]*listening), last: make(map[string]endedListener)}
}

// listening is one open listener. A wake hook has a stop.
type listening struct {
	kind         string
	since, begun time.Time // of the listener, and of its current call
	until        time.Time
	scope        waitScope
	stop         context.CancelCauseFunc
}

// waitScope is what a wait that reports mail covers. Any other listener has none.
type waitScope struct {
	kind  string
	rooms []string // none: every room
}

const (
	waitFiltered   = "filtered"
	waitUnfiltered = "unfiltered"
)

func (s waitScope) covers(room string) bool {
	return len(s.rooms) == 0 || slices.Contains(s.rooms, room)
}

var errOtherWait = codedErr(ErrorNotAllowed, "another wait is open for this agent")

// begin opens a listener. It ends the wake hook of the label, if one is open.
func (b *AgentBoard) begin(label string, o ListenOpts, scope waitScope) (end func(why string)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, l := range b.open[label] {
		if l.stop != nil {
			l.stop(errOtherWait)
		}
	}
	return b.add(label, o, &listening{scope: scope})
}

// claimWake opens the wake hook's listener of a label if nothing else listens
// for it (D195). A listener that opens later ends it through the context.
func (b *AgentBoard) claimWake(ctx context.Context, label string, o ListenOpts) (context.Context, func(why string), error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.open[label]) > 0 {
		return nil, nil, errOtherWait
	}
	ctx, stop := context.WithCancelCause(ctx)
	end := b.add(label, o, &listening{stop: stop})
	return ctx, func(why string) { end(why); stop(nil) }, nil
}

func (b *AgentBoard) add(label string, o ListenOpts, l *listening) (end func(why string)) {
	now := time.Now()
	l.kind, l.since, l.begun, l.until = o.Kind, o.Since, now, o.Until
	if l.since.IsZero() || l.since.After(now) {
		l.since = now
	}
	b.open[label] = append(b.open[label], l)
	return func(why string) {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.open[label] = slices.DeleteFunc(b.open[label], func(x *listening) bool { return x == l })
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

func (b *AgentBoard) Listening(label string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.listening(label)
}

func (b *AgentBoard) listening(label string) bool {
	return len(b.open[label]) > 0 || b.last[label].openAt(time.Now())
}

// waitSnapshot reports whether anything listens for the label, and what, and
// notes in each room the widest wait that covers it.
func (b *AgentBoard) waitSnapshot(label string, rooms []IdentityRoom) (bool, *Listener) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, l := range b.open[label] {
		for i := range rooms {
			if l.scope.kind != "" && rooms[i].Wait != waitUnfiltered && l.scope.covers(rooms[i].ID) {
				rooms[i].Wait = l.scope.kind
			}
		}
	}
	listener := b.listener(label)
	return b.listening(label), &listener
}

func (s *Surface) Listening(label string) bool { return s.board.Listening(label) }
