package node

import (
	"fmt"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

// Rejected confirmations keep the same unread backlog on every pass.
func BenchmarkSeenAcrossRooms(b *testing.B) {
	e := newSurf(b)
	ctx := b.Context()
	a, r := e.agent("alice"), e.agent("reader")
	for i := range 7 {
		if _, err := e.s.CreateRoom(ctx, fmt.Sprintf("team%d", i)); err != nil {
			b.Fatal(err)
		}
	}
	var reads []store.Read
	for i := range 160 {
		m := e.send(SendInput{Agent: a, Room: fmt.Sprintf("team%d", i%7), Text: strings.Repeat("x", 1024), To: []string{r}})
		reads = append(reads, store.Read{Key: m.ID, Version: m.ID})
	}
	for _, n := range []int{1, 160} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			for b.Loop() {
				result, err := e.s.Seen(ctx, r, reads[:n])
				if err != nil || len(result) != n || result[n-1].Reason != SeenNotShown {
					b.Fatalf("%+v: %v", result, err)
				}
			}
		})
	}
}

func TestSeenAcrossRoomsKeepsRequestOrderAndChecksVersions(t *testing.T) {
	e := newSurf(t)
	ctx := t.Context()
	a, b := e.agent("alice"), e.agent("bob")
	if _, err := e.s.CreateRoom(ctx, "team"); err != nil {
		t.Fatal(err)
	}
	local := e.send(SendInput{Agent: a, Text: "draft"})
	team := e.send(SendInput{Agent: a, Room: "team", Text: "ready"})
	if got := len(e.inbox(b)); got != 2 {
		t.Fatalf("got %d entries", got)
	}
	e.send(SendInput{Agent: a, Replaces: local.ID, Text: "edited"})
	// Put both real keys beyond the first lookup batch. Unknown records
	// and requests stay in their original positions in the response.
	reads := make([]store.Read, 257)
	for i := range reads {
		reads[i].Key = fmt.Sprintf("%064x", i)
	}
	reads = append(reads, store.Read{Key: team.ID, Version: team.ID}, store.Read{Key: "q_absent"}, store.Read{Key: local.ID, Version: local.ID})
	results, err := e.s.Seen(ctx, b, reads)
	if err != nil || len(results) != len(reads) {
		t.Fatalf("got %d results: %v", len(results), err)
	}
	for i, r := range results {
		want := SeenNotShown
		switch r.Key {
		case team.ID:
			want = ""
		case local.ID:
			want = SeenVersionChanged
		}
		if r.Key != reads[i].Key || r.Confirmed != (want == "") || r.Reason != want {
			t.Fatalf("result %d: %+v, want key %s reason %q", i, r, reads[i].Key, want)
		}
	}
	onlyEntry(t, e.read(b), local.ID)
}
