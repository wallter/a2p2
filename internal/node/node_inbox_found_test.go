package node

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestEarlierCountsEveryMessageBeforeTheLabelRegistered(t *testing.T) {
	t.Parallel()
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
	bob := e.agent("bob")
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

	if v.Earlier != want {
		t.Fatalf("Earlier = %d, want %d", v.Earlier, want)
	}
}
