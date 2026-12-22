package node

import (
	"context"
	"sync"
	"time"
)

type AgentBoard struct {
	mu     sync.Mutex
	listen map[string]map[waitScope]int
	wakes  map[string]context.CancelCauseFunc // the one wake wait of a label
	users  map[string]time.Time               // when a label last made a call in its own name

	started time.Time // with the daemon: nothing is known of before
	open    map[string]map[*listening]bool
	last    map[string]endedListener
}

func NewAgentBoard() *AgentBoard {
	return &AgentBoard{listen: make(map[string]map[waitScope]int), wakes: make(map[string]context.CancelCauseFunc), users: make(map[string]time.Time),
		started: time.Now(), open: make(map[string]map[*listening]bool), last: make(map[string]endedListener)}
}

type waitScope struct {
	room, kind string
}

const (
	waitFiltered   = "filtered"
	waitUnfiltered = "unfiltered"
)

func (b *AgentBoard) openWait(label string, scope waitScope) (done func()) {
	b.mu.Lock()
	if end := b.wakes[label]; end != nil {
		end(errOtherWait)
	}
	if b.listen[label] == nil {
		b.listen[label] = make(map[waitScope]int)
	}
	b.listen[label][scope]++
	b.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			waits := b.listen[label]
			waits[scope]--
			if waits[scope] == 0 {
				delete(waits, scope)
			}
			if len(waits) == 0 {
				delete(b.listen, label)
			}
		})
	}
}

func (b *AgentBoard) Listening(label string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.listening(label)
}

func (b *AgentBoard) listening(label string) bool {
	return len(b.listen[label]) > 0 || b.wakes[label] != nil || b.last[label].openAt(time.Now())
}

var errOtherWait = codedErr(ErrorNotAllowed, "another wait is open for this agent")

// claimWake opens the wake wait of a label if nobody waits for it (D195). An
// ordinary wait that opens later ends it through the context.
func (b *AgentBoard) claimWake(ctx context.Context, label string) (context.Context, func(), error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.listen[label]) > 0 || b.wakes[label] != nil {
		return nil, nil, errOtherWait
	}
	ctx, end := context.WithCancelCause(ctx)
	b.wakes[label] = end
	return ctx, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		delete(b.wakes, label)
		end(nil)
	}, nil
}

func (b *AgentBoard) usedAt(label string) time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.users[label]
}

func (b *AgentBoard) used(label string, at time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.users) >= maxActiveMarks {
		clear(b.users)
	}
	b.users[label] = at
}

func (s *Surface) Listening(label string) bool { return s.board.Listening(label) }
