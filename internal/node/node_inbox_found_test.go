package node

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
	for _, c := range []struct{ before, after, want int }{{60, 10, MaxEarlier}, {50, 200, 50}, {7, 120, 7}} {
		t.Run(fmt.Sprintf("%d before, %d after", c.before, c.after), func(t *testing.T) {
			earlierCase(t, c.before, c.after, c.want)
		})
	}
}

func earlierCase(t *testing.T, before, after, want int) {
	ctx := context.Background()
	e := newSurf(t)
	at := time.Now().Truncate(time.Millisecond)
	e.now = func() time.Time { return at }
	e.restart()
	alice, carol := e.agent("alice"), e.agent("carol")
	for i := range before {
		e.send(SendInput{Agent: alice, Text: fmt.Sprintf("old %02d", i)})
	}
	at = at.Add(time.Minute)
	bob := e.agent("bob") // registers now; FirstSeen is at
	at = at.Add(time.Minute)
	for i := range after {
		e.send(SendInput{Agent: alice, Text: fmt.Sprintf("new %02d", i), To: []string{carol}})
	}
	v, err := e.s.Inbox(ctx, bob, "", InboxOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Entries) != 0 {
		t.Fatalf("bob's inbox is not empty: %d entries", len(v.Entries))
	}
	// the messages signed before bob registered, capped at MaxEarlier,
	// however many came after
	if v.Earlier != want {
		t.Fatalf("Earlier = %d, want %d", v.Earlier, want)
	}
}
