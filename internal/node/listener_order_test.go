package node

import (
	"testing"
	"time"
)

// Whoever looks sees the agent's own wait, not a watcher that has run for longer.
func TestAWatcherIsNamedOnlyIfNoOtherListenerIsOpen(t *testing.T) {
	t.Parallel()
	b := NewAgentBoard()
	now := time.Now()
	begin := func(kind string, ago time.Duration) func(string) {
		_, end, err := b.begin(t.Context(), "w", ListenOpts{Kind: kind, Since: now.Add(-ago)}, waitScope{})
		if err != nil {
			t.Fatal(err)
		}
		return end
	}
	begin(ListenWatch, 3*time.Hour)
	if l := b.listener("w"); l.Kind != ListenWatch || l.Others != 0 {
		t.Fatalf("a watcher alone: %+v", l)
	}
	end := begin(ListenWait, time.Hour)
	begin(ListenInbox, time.Minute)
	if l := b.listener("w"); l.Kind != ListenWait || l.Others != 2 {
		t.Fatalf("the oldest of the others: %+v", l)
	}
	end(EndedMail)
	if l := b.listener("w"); l.Kind != ListenInbox || l.Others != 1 {
		t.Fatalf("after the wait: %+v", l)
	}
}
