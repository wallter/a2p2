package node

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

// Not parallel: it shortens the short ids to make them collide.
func TestSeenRefusesAnAmbiguousShortIDOrVersionAndNamesTheFullOnes(t *testing.T) {
	shortLen = 2
	defer func() { shortLen = ShortIDLen }()
	e := newSurf(t)
	ctx := context.Background()
	alice, bob := e.agent("alice"), e.agent("bob")
	// What stands beside an ambiguous one, in this room or another, is
	// confirmed and reported.
	if _, err := e.s.CreateRoom(ctx, "team"); err != nil {
		t.Fatal(err)
	}
	refused := func(r store.Read, a, b string) {
		t.Helper()
		one := e.send(SendInput{Agent: alice, Room: "team", Text: "fine", To: []string{bob}})
		if _, err := e.s.Inbox(ctx, bob, "team", InboxOpts{}); err != nil {
			t.Fatal(err)
		}
		res, err := e.s.Seen(ctx, bob, []store.Read{{Key: one.ID, Version: one.ID}, r})
		if err != nil || !res[0].Confirmed || res[1].Confirmed || res[1].Reason != SeenAmbiguous ||
			!slices.Contains(res[1].Full, a) || !slices.Contains(res[1].Full, b) {
			t.Fatalf("seen %+v: %+v %v, want a refusal naming %s and %s", r, res, err, a, b)
		}
	}
	// pair sends until two ids share their first two characters.
	pair := func(send func() string) (string, string) {
		by := map[string]string{}
		for range 400 {
			id := send()
			if o, ok := by[id[:2]]; ok {
				return o, id
			}
			by[id[:2]] = id
		}
		t.Fatal("no two ids share their first two characters")
		return "", ""
	}
	m := e.send(SendInput{Agent: alice, Text: "first", To: []string{bob}})
	a, b := pair(func() string {
		return e.send(SendInput{Agent: alice, Replaces: m.ID, Text: "edited"}).ID
	})
	es := e.inbox(bob)
	if len(es) != 1 || es[0].Version != b || !es[0].IDsFull {
		t.Fatalf("%+v, want the edit %s, and full ids for the command that confirms it", es, b)
	}
	refused(store.Read{Key: m.ID, Version: b[:2]}, a, b)
	res, err := e.s.Seen(ctx, bob, []store.Read{{Key: m.ID, Version: b}})
	if err != nil || !res[0].Confirmed {
		t.Fatalf("the full version: %+v %v", res, err)
	}

	a, b = pair(func() string { return e.send(SendInput{Agent: alice, Text: "message", To: []string{bob}}).ID })
	e.inbox(bob)
	refused(store.Read{Key: a[:2]}, a, b)
	res, err = e.s.Seen(ctx, bob, []store.Read{{Key: a}})
	if err != nil || !res[0].Confirmed || res[0].Version != a {
		t.Fatalf("the full id: %+v %v", res, err)
	}
}

func TestAShortVersionConfirmsOnlyTheVersionShown(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	ctx := context.Background()
	alice, bob := e.agent("alice"), e.agent("bob")
	m := e.send(SendInput{Agent: alice, Text: "first", To: []string{bob}})
	seen := func(version string) SeenResult {
		t.Helper()
		res, err := e.s.Seen(ctx, bob, []store.Read{{Key: ShortID(m.ID), Version: version}})
		if err != nil || len(res) != 1 {
			t.Fatalf("%+v %v", res, err)
		}
		return res[0]
	}
	if r := seen(""); r.Confirmed || r.Reason != SeenNotShown {
		t.Fatalf("before the inbox showed it: %+v", r)
	}
	e.inbox(bob)
	one := e.send(SendInput{Agent: alice, Replaces: m.ID, Text: "second"})
	if r := seen(ShortID(one.ID)); r.Confirmed || r.Reason != SeenNotShown {
		t.Fatalf("an edit not shown yet: %+v", r)
	}
	e.inbox(bob)
	if r := seen(""); r.Confirmed || r.Reason != SeenVersionChanged {
		t.Fatalf("the first text, once the edit was shown: %+v", r)
	}
	if r := seen(strings.ToUpper(ShortID(one.ID))); !r.Confirmed || r.Key != m.ID || r.Version != one.ID {
		t.Fatalf("the edit shown: %+v", r)
	}

	// The bare ID confirms the first text also when an edit came meanwhile.
	m = e.send(SendInput{Agent: alice, Text: "first", To: []string{bob}})
	e.inbox(bob)
	one = e.send(SendInput{Agent: alice, Replaces: m.ID, Text: "second"})
	if r := seen(""); !r.Confirmed || r.Version != m.ID {
		t.Fatalf("the first text, the last one shown: %+v", r)
	}
	if es := e.inbox(bob); len(es) != 1 || es[0].Kind != EntryReplaced || es[0].Version != one.ID {
		t.Fatalf("%+v, want one notice of the edit", es)
	}
}
