package node

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// Only a message that is still shown, names an agent of this machine and was
// written after its last use of a2p2 waits for it, in whichever room it is.
func TestMailWaitsForAnInactiveAgentOnlyWhileItIsShownAndNewerThanItsLastUse(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	clock := *lclock()
	e.now = func() time.Time { return clock }
	e.restart()
	ctx := t.Context()
	other, err := e.s.CreateRoom(ctx, "other")
	if err != nil {
		t.Fatal(err)
	}
	lead := e.agent("lead")
	early := e.agent("read-before")
	e.send(SendInput{Agent: lead, To: []string{early}, Text: "before its last use"})
	clock = clock.Add(time.Hour)
	for _, label := range []string{"read-before", "local-room", "far-room", "withdrawn", "unnamed"} {
		e.agent(label)
	}
	clock = clock.Add(time.Hour)
	e.send(SendInput{Agent: lead, To: []string{"local-room"}, Text: "one"})
	e.send(SendInput{Agent: lead, To: []string{"local-room"}, Text: "two"})
	e.send(SendInput{Agent: lead, Room: other.ID, To: []string{"far-room"}, Text: "three"})
	gone := e.send(SendInput{Agent: lead, To: []string{"withdrawn"}, Text: "four"})
	e.send(SendInput{Agent: lead, Replaces: gone.ID})
	e.send(SendInput{Agent: lead, Text: `"to": unnamed`})
	clock = clock.Add(IdleAfter)
	e.agent("lead")
	st, err := e.s.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, a := range st.IdleWithMail {
		label, _, _ := strings.Cut(a, "@")
		got = append(got, label)
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"far-room", "local-room"}) {
		t.Fatalf("waiting: %v", got)
	}
}

// Status and peers with agents that are not active look through the rooms for
// mail that waits for them.
func BenchmarkListsWithInactiveAgents(b *testing.B) {
	const rooms, idle = 5, 10
	for _, n := range []int{1_000, 10_000, 50_000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			e := newSurf(b)
			now := time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)
			clock := now.Add(-29 * 24 * time.Hour)
			e.now = func() time.Time { return clock }
			e.restart()
			for i := range idle {
				e.agent(fmt.Sprintf("idle%d", i))
			}
			ids := []string{e.s.local}
			for i := 1; i < rooms; i++ {
				r, err := e.s.CreateRoom(b.Context(), fmt.Sprintf("room%d", i))
				if err != nil {
					b.Fatal(err)
				}
				ids = append(ids, r.ID)
			}
			clock = now.Add(-25 * 24 * time.Hour)
			lead, reader := e.agent("lead"), e.agent("reader")
			step := 25 * 24 * time.Hour / time.Duration(n+1)
			for i := range n {
				clock = clock.Add(step)
				in := SendInput{Agent: lead, Room: ids[i%rooms], Text: "progress report"}
				switch {
				// Half of the inactive agents have mail, the other half
				// none, so that the whole history is looked through.
				case i < idle/2:
					in.To = []string{fmt.Sprintf("idle%d", i)}
				case i%2 == 0:
					in.To = []string{reader}
				}
				e.send(in)
			}
			clock = now
			e.agent("lead")
			e.agent("reader")
			b.Run("status", func(b *testing.B) {
				for b.Loop() {
					if _, err := e.s.Status(b.Context()); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run("peers", func(b *testing.B) {
				for b.Loop() {
					if _, err := e.s.PeerStatus(b.Context()); err != nil {
						b.Fatal(err)
					}
				}
			})
		})
	}
}
