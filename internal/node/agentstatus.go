package node

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// AgentBoard is the daemon's one record of what listens for the mail of each
// local agent. It is kept in memory only and outlives a Surface.
type AgentBoard struct {
	mu      sync.Mutex
	started time.Time                // with the daemon: nothing is known of before
	open    map[string][]*listening  // the open listeners of a label
	last    map[string]endedListener // how the last one of a label ended

	told    map[string]map[string]string // the versions signalled to a label, by key, until seen
	printAt map[string]time.Time         // when a wait last printed mail for a label
}

func NewAgentBoard() *AgentBoard {
	return &AgentBoard{started: time.Now(), open: make(map[string][]*listening), last: make(map[string]endedListener),
		told: make(map[string]map[string]string), printAt: make(map[string]time.Time)}
}

// listening is one open listener.
type listening struct {
	kind         string
	since, begun time.Time // of the listener, and of its current call
	until        time.Time
	scope        waitScope
	stop         context.CancelCauseFunc
}

// waitScope is what a wait that reports mail covers. Any other listener has none.
type waitScope struct {
	kind   string
	rooms  []string // none: every room
	filter string   // the authors and first words it takes
}

const (
	waitFiltered   = "filtered"
	waitUnfiltered = "unfiltered"
)

func (s waitScope) covers(room string) bool {
	return len(s.rooms) == 0 || slices.Contains(s.rooms, room)
}

var (
	errOtherWait = codedErr(ErrorNotAllowed, "another wait is open for this agent")
	errNewerWait = codedErr(ErrorNotAllowed, "a newer wait of this agent took over")
)

// begin opens a listener. A wake hook opens only if nothing else listens for
// the label, and ends when something does (D195). Of two waits for the same
// mail the newer one stays: an agent that starts another has lost the first.
func (b *AgentBoard) begin(ctx context.Context, label string, o ListenOpts, scope waitScope) (context.Context, func(why string), error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	if o.Since.IsZero() || o.Since.After(now) {
		o.Since = now
	}
	open := b.open[label]
	if o.Kind == ListenHook && len(open) > 0 {
		return ctx, nil, errOtherWait
	}
	same := func(l *listening) bool {
		return o.Kind == ListenWait && l.kind == ListenWait && l.scope.filter == scope.filter && slices.Equal(l.scope.rooms, scope.rooms)
	}
	if last := b.last[label]; same(&last.listening) && last.since.After(o.Since) {
		return ctx, nil, errNewerWait
	}
	for _, l := range open {
		if same(l) && l.since.After(o.Since) {
			return ctx, nil, errNewerWait
		}
	}
	for _, l := range open {
		if l.kind == ListenHook {
			l.stop(errOtherWait)
		} else if same(l) && l.since.Before(o.Since) {
			l.stop(errNewerWait)
		}
	}
	ctx, stop := context.WithCancelCause(ctx)
	end := b.add(label, o, &listening{begun: now, scope: scope, stop: stop})
	return ctx, func(why string) { end(why); stop(nil) }, nil
}

func (b *AgentBoard) add(label string, o ListenOpts, l *listening) (end func(why string)) {
	l.kind, l.since, l.until = o.Kind, o.Since, o.Until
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

// maxTold bounds the signalled versions kept for one label. Forgetting them
// costs a repeated signal.
const maxTold = 4 * MaxSignalled

func (b *AgentBoard) signalled(label string) map[string]string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return maps.Clone(b.told[label])
}

func (b *AgentBoard) signal(label string, reads []store.Read) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.told[label] == nil || len(b.told[label])+len(reads) > maxTold {
		b.told[label] = make(map[string]string, len(reads))
	}
	for _, r := range reads {
		b.told[label][r.Key] = r.Version
	}
}

func (b *AgentBoard) seen(label string, res []SeenResult) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, r := range res {
		if r.Confirmed {
			delete(b.told[label], r.Key)
		}
	}
	if len(b.told[label]) == 0 {
		delete(b.told, label)
	}
}

func (b *AgentBoard) printed(label string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.printAt[label] = time.Now()
}

// hooksSilent says whether hooks still leave out what waits printed. A daemon
// that does not know when that was counts from its own start.
func (b *AgentBoard) hooksSilent(label string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	at, ok := b.printAt[label]
	if !ok {
		at = b.started
	}
	return time.Since(at) < hookSilence
}
