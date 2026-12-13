package node

// Hunt: the one failing test for the bug found. Run with:
//
//	go test -run TestHunt ./internal/node

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// Earlier (the "N earlier messages are in a2p2 history" hint, F4) must
// count every message signed before the label registered, capped at
// MaxEarlier a room: docs/design/06d-tools.md says "only messages signed
// before the label registered count ... the daemon counts at most 50
// messages a room and the local API's inbox carries the number as
// earlier". earlierMessages inspects only the room's newest MaxEarlier
// entries, so messages posted after the label registered — which never
// reach the new label's inbox when addressed to others — push
// pre-registration messages out of the count.
func TestEarlierCountsEveryMessageBeforeTheLabelRegistered(t *testing.T) {
	ctx := context.Background()
	e := newSurf(t)
	at := time.Now().Truncate(time.Millisecond)
	e.now = func() time.Time { return at }
	e.restart()
	alice, carol := e.agent("alice"), e.agent("carol")
	for i := 0; i < 60; i++ {
		e.send(SendInput{Agent: alice, Text: fmt.Sprintf("old %02d", i)})
	}
	at = at.Add(time.Minute)
	bob := e.agent("bob") // registers now; FirstSeen is at
	at = at.Add(time.Minute)
	for i := 0; i < 10; i++ {
		e.send(SendInput{Agent: alice, Text: fmt.Sprintf("new %02d", i), To: []string{carol}})
	}
	v, err := e.s.Inbox(ctx, bob, "", InboxOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Entries) != 0 {
		t.Fatalf("bob's inbox is not empty: %d entries", len(v.Entries))
	}
	// 60 messages were signed before bob registered: the count is them,
	// capped at MaxEarlier ("50 or more earlier messages"), not the 40
	// pre-registration messages that fit in the newest page of 50.
	if v.Earlier != MaxEarlier {
		t.Fatalf("Earlier = %d, want %d", v.Earlier, MaxEarlier)
	}
}
