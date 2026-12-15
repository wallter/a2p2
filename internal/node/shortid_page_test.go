package node

import (
	"fmt"
	"strings"
	"testing"
)

func BenchmarkShortIDs(b *testing.B) {
	e := newSurf(b)
	ctx := b.Context()
	a := e.agent("alice")
	root := e.send(SendInput{Agent: a, Text: "root"})
	page := []Entry{{ID: root.ID}}
	for range 159 {
		m := e.send(SendInput{Agent: a, ReplyTo: root.ID, Text: "ready"})
		page = append(page, Entry{ID: m.ID, Parent: root.ID, Thread: root.ID})
	}
	for _, rooms := range []int{1, 8} {
		for i := 1; i < rooms; i++ {
			if _, err := e.s.CreateRoom(ctx, fmt.Sprintf("team%d", i)); err != nil {
				b.Fatal(err)
			}
		}
		for _, n := range []int{1, 160} {
			b.Run(fmt.Sprintf("rooms-%d/page-%d", rooms, n), func(b *testing.B) {
				for b.Loop() {
					if err := e.s.markShortShared(ctx, page[:n]); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
		b.Run(fmt.Sprintf("rooms-%d/resolve", rooms), func(b *testing.B) {
			short := ShortID(root.ID)
			for b.Loop() {
				if id, err := e.s.resolveID(ctx, short); err != nil || id != root.ID {
					b.Fatalf("%q %v", id, err)
				}
			}
		})
	}
}

func TestShortIDPageChecksEveryBatchAndReference(t *testing.T) {
	e := newSurf(t)
	a := e.agent("alice")
	root := e.send(SendInput{Agent: a, Text: "root"})
	// Every synthetic reference has the same prefix as root but points
	// to a missing record. None may shorten to root's ID.
	var page []Entry
	for i := 0; len(page) < 513; i++ {
		missing := ShortID(root.ID) + fmt.Sprintf("%052x", i)
		if missing == root.ID {
			continue
		}
		x := Entry{ID: root.ID}
		switch i % 3 {
		case 0:
			x.ID = missing
		case 1:
			x.Parent = missing
		case 2:
			x.Thread = missing
		}
		page = append(page, x)
	}
	page = append(page, Entry{ID: root.ID}, Entry{ID: "q_request"})
	if err := e.s.markShortShared(t.Context(), page); err != nil {
		t.Fatal(err)
	}
	for i, x := range page {
		if x.IDsFull != (i < 513) {
			t.Fatalf("entry %d: ids_full=%v", i, x.IDsFull)
		}
	}
}

func TestShortIDsConflictAcrossRoomsUntilLeave(t *testing.T) {
	shortLen = 1
	defer func() { shortLen = ShortIDLen }()
	e := newSurf(t)
	a := e.agent("alice")
	ctx := t.Context()
	byPrefix := map[string]string{}
	// At most 17 rooms guarantee a repeated hex digit.
	for i := range 17 {
		room, err := e.s.CreateRoom(ctx, fmt.Sprintf("team%d", i))
		if err != nil {
			t.Fatal(err)
		}
		id := e.send(SendInput{Agent: a, Room: room.ID, Text: "hello"}).ID
		prefix := ShortID(id)
		prev := byPrefix[prefix]
		if prev == "" {
			byPrefix[prefix] = id
			continue
		}
		if _, err := e.s.resolveID(ctx, prefix); !isUser(err) {
			t.Fatalf("ambiguous prefix accepted: %v", err)
		}
		page := []Entry{{ID: prev}, {ID: id}}
		if err := e.s.markShortShared(ctx, page); err != nil || !page[0].IDsFull || !page[1].IDsFull {
			t.Fatalf("missing conflict: %+v %v", page, err)
		}
		if err := e.s.Leave(ctx, room.ID); err != nil {
			t.Fatal(err)
		}
		if got, err := e.s.resolveID(ctx, prefix); err != nil || got != prev {
			t.Fatalf("after leaving: got %s want %s: %v", got, prev, err)
		}
		page = []Entry{{ID: prev}}
		if err := e.s.markShortShared(ctx, page); err != nil || page[0].IDsFull {
			t.Fatalf("left room still counted: %+v %v", page, err)
		}
		return
	}
	t.Fatal("expected a prefix collision")
}

func TestShortIDOfHiddenAuthorIsNotResolvedButPreventsShortening(t *testing.T) {
	a, _, id := shrinkAdmitted(t)
	ctx := t.Context()
	s, err := OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	p := ShortID(id)
	if got, err := s.resolveID(ctx, p); err != nil || got != p {
		t.Fatalf("hidden prefix resolved to %q: %v", got, err)
	}
	// The last digit differs while the prefix stays the same.
	last := "0"
	if strings.HasSuffix(id, last) {
		last = "1"
	}
	page := []Entry{{Parent: id[:len(id)-1] + last}}
	if err := s.markShortShared(ctx, page); err != nil || !page[0].IDsFull {
		t.Fatalf("missed hidden collision: %+v %v", page, err)
	}
}
