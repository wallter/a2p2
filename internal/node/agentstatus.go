package node

import (
	"sync"
	"time"
)

const DefaultStatusStale = 10 * time.Minute

type AgentBoard struct {
	mu     sync.Mutex
	listen map[string]map[waitScope]int
}

func NewAgentBoard(_ time.Duration) *AgentBoard {
	return &AgentBoard{listen: make(map[string]map[waitScope]int)}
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
	return len(b.listen[label]) > 0
}

func (s *Surface) Listening(label string) bool { return s.board.Listening(label) }
