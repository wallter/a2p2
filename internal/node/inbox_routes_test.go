package node

import (
	"fmt"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// Each reader follows the same stream. Only its last message is for this
// reader. Measure a repeated inbox walk, without moving the seen cursor.
func BenchmarkInboxDirectGap(b *testing.B) {
	for _, gap := range []int{0, 200, 1400, 4200} {
		b.Run(fmt.Sprint(gap), func(b *testing.B) {
			e := newSurf(b)
			a, reader, other := e.agent("alice"), e.agent("reader"), e.agent("other")
			for range gap {
				e.send(SendInput{Agent: a, Text: "Update", To: []string{other}})
			}
			last := e.send(SendInput{Agent: a, Text: "Ready", To: []string{reader}})
			read := func() {
				v, err := e.s.inbox(b.Context(), "reader", e.s.local, "", nil)
				if err != nil || len(v.Entries) != 1 || v.Entries[0].ID != last.ID || len(v.Waiting) != 0 {
					b.Fatalf("got %d entries, %v, %v", len(v.Entries), v.Waiting, err)
				}
			}
			read()
			b.ReportAllocs()
			for b.Loop() {
				read()
			}
		})
	}
}

func TestWarmInboxSkipsOnlyOtherRecipients(t *testing.T) {
	e := newSurf(t)
	sender, reader, other := e.agent("sender"), e.agent("reader"), e.agent("other")
	var middle string
	for i := range 5 * walkBatch {
		id := e.send(SendInput{Agent: sender, To: []string{other}, Text: "elsewhere"}).ID
		if i == 2*walkBatch {
			middle = id
		}
	}
	last := e.send(SendInput{Agent: sender, To: []string{reader}, Text: "draft"})
	var kept atomic.Int64
	keepHook = func() { kept.Add(1) }
	defer func() { keepHook = nil }()
	read := func() []Entry {
		t.Helper()
		kept.Store(0)
		v, err := e.s.m.Inbox(t.Context(), e.s.local, "reader")
		if err != nil || len(v.Waiting) != 0 {
			t.Fatalf("read: %v, waits %v", err, v.Waiting)
		}
		return v.Entries
	}
	cold := read()
	onlyEntry(t, cold, last.ID)
	if kept.Load() < 5*walkBatch {
		t.Fatalf("cold walk decoded only %d records", kept.Load())
	}
	if warm := read(); !reflect.DeepEqual(cold, warm) || kept.Load() > walkBatch+2 {
		t.Fatalf("warm walk decoded %d records and returned %v", kept.Load(), warm)
	}
	// A warm walk alone cannot grant a receipt, and the next listing
	// must still load the winning version in its own transaction.
	res, err := e.s.Seen(t.Context(), reader, []store.Read{{Key: cold[0].Key, Version: cold[0].Version}})
	if err != nil || len(res) != 1 || res[0].Confirmed {
		t.Fatalf("unlisted confirmation: %v %v", res, err)
	}
	e.send(SendInput{Agent: sender, Replaces: last.ID, Text: "published"})
	shared := e.send(SendInput{Agent: sender, To: []string{reader, other}, Text: "shared"})
	post := e.send(SendInput{Agent: sender, Text: "post"})
	got := e.read(reader)
	if len(got) != 3 || got[0].ID != last.ID || got[0].Text != "published" || got[1].ID != shared.ID || got[2].ID != post.ID {
		t.Fatalf("after edit: %v", got)
	}
	if len(read()) != 0 {
		t.Fatal("confirmed entries returned again")
	}
	if err := e.s.m.SetLevel(t.Context(), e.s.local, "reader", store.LevelNone); err != nil {
		t.Fatal(err)
	}
	missed := e.send(SendInput{Agent: sender, To: []string{reader}, Text: "muted"})
	if err := e.s.m.SetLevel(t.Context(), e.s.local, "reader", store.LevelAll); err != nil {
		t.Fatal(err)
	}
	skipped, err := e.s.m.Skipped(t.Context(), e.s.local, "reader")
	if err != nil {
		t.Fatal(err)
	}
	onlyEntry(t, skipped, missed.ID)
	v, err := e.s.m.Inbox(t.Context(), e.s.local, "other")
	if err != nil || len(v.Entries) != 5*walkBatch+2 || v.Entries[2*walkBatch].ID != middle {
		t.Fatalf("other reader got %d entries: %v", len(v.Entries), err)
	}
}

func TestInboxRoutesRespectLinksGenerationsAndEviction(t *testing.T) {
	var c inboxRoutes
	k := streamKey{"author", "epoch"}
	end := int64(len(c.pages)*routeBlock + 1)
	v := &roomView{room: "room", gen: 1, contig: map[streamKey]int64{k: 3}}
	row := func(n int64) store.ReadRecord {
		return store.ReadRecord{Author: k.author, Fields: core.RecordFields{Kind: core.KindMessage, Room: v.room, Epoch: k.epoch, Seq: n, To: []core.Addressee{{Node: "here", Agent: "one"}}}}
	}
	rows := []store.ReadRecord{row(1), row(2), row(3)}
	rows[0].Fields.Links = []core.Link{{Epoch: "earlier", Seq: 1}}
	c.remember(v, k, 1, rows)
	if c.skip(v, k, 1, "two") != 0 || c.skip(v, k, 2, "one") != 0 || c.skip(v, k, 2, "two") != 2 {
		t.Fatal("skipped a link or a possible match, or missed an unrelated run")
	}
	v.gen++
	if c.skip(v, k, 2, "two") != 0 {
		t.Fatal("reused old generation after rejoin")
	}
	v.gen--
	v.room = "other"
	if c.skip(v, k, 2, "two") != 0 {
		t.Fatal("reused position from another room")
	}
	v.room = "room"
	v.contig[k] = end
	c.remember(v, k, end, []store.ReadRecord{row(end)})
	c.remember(v, k, 1, rows)
	if len(c.index) != 1 || c.skip(v, k, 2, "two") != 0 || c.skip(v, k, end, "two") != 1 {
		t.Fatal("overlapping slots must favor the current tail")
	}
}

// Cycle through rooms with separate streams. Each operation reads one room
// after the reader has visited all rooms in that group.
func BenchmarkInboxAcrossRooms(b *testing.B) {
	e := newSurf(b)
	sender, reader, other := e.agent("alice"), e.agent("reader"), e.agent("other")
	var rooms, want [16]string
	for i := range rooms {
		r, err := e.s.CreateRoom(b.Context(), fmt.Sprintf("room%d", i))
		if err != nil {
			b.Fatal(err)
		}
		rooms[i] = r.ID
		for range 639 {
			e.send(SendInput{Agent: sender, Room: r.ID, To: []string{other}, Text: "Update"})
		}
		want[i] = e.send(SendInput{Agent: sender, Room: r.ID, To: []string{reader}, Text: "Ready"}).ID
	}
	for _, n := range []int{1, 8, 16} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			read := func(i int) {
				v, err := e.s.m.Inbox(b.Context(), rooms[i], "reader")
				if err != nil || len(v.Entries) != 1 || v.Entries[0].ID != want[i] || len(v.Waiting) > 0 {
					b.Fatalf("room %d got %d entries, %v, %v", i, len(v.Entries), v.Waiting, err)
				}
			}
			for i := range n {
				read(i)
			}
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				read(i % n)
				i++
			}
		})
	}
}

// Two rooms can use the same stream coordinates. No room should displace
// another room's hints while there is capacity for both.
func TestInboxRoutesShareCapacityAcrossRooms(t *testing.T) {
	var c inboxRoutes
	k := streamKey{"author", "epoch"}
	v := &roomView{gen: 1, contig: map[streamKey]int64{k: 2}}
	add := func(i int, seq int64) {
		v.room = fmt.Sprintf("room%d", i)
		f := core.RecordFields{
			Kind: core.KindMessage, Room: v.room, Epoch: k.epoch, Seq: seq,
			To: []core.Addressee{{Node: "here", Agent: fmt.Sprintf("reader%d", i)}},
		}
		c.remember(v, k, seq, []store.ReadRecord{{Author: k.author, Fields: f}})
	}
	for i := range len(c.pages) {
		add(i, 2)
	}
	for i := range len(c.pages) {
		v.room = fmt.Sprintf("room%d", i)
		if c.skip(v, k, 2, "other") != 1 || c.skip(v, k, 2, fmt.Sprintf("reader%d", i)) != 0 {
			t.Fatalf("missing or incorrect destination for %s", v.room)
		}
	}
	// The next insertion reuses a page. Its unwritten second position
	// must be unknown, whichever page was chosen.
	add(len(c.pages), 1)
	if len(c.index) != len(c.pages) || c.skip(v, k, 1, "other") != 1 || c.skip(v, k, 2, "other") != 0 {
		t.Fatal("overflow grew the index or retained the previous room's hint")
	}
	for _, p := range c.pages {
		if c.index[p.routeKey] != p {
			t.Fatal("evicted key still refers to a reused page")
		}
	}
}

// A matching checksum must leave the actual addressee check to the reader.
func TestInboxRoutesReadBothLabelsOnChecksumCollision(t *testing.T) {
	const a, b = "re25a812c48cf6247", "re1d1a330c1d4be3c"
	if routeLabel(a) != routeLabel(b) || routeLabel(a) == 0 {
		t.Fatal("expected two labels with the same nonzero checksum")
	}
	e := newSurf(t)
	sender, first, second := e.agent("sender"), e.agent(a), e.agent(b)
	// The first stream record is always loaded separately.
	e.send(SendInput{Agent: sender, To: []string{e.agent("other")}, Text: "start"})
	msg := e.send(SendInput{Agent: sender, To: []string{first}, Text: "only for the first reader"})
	onlyEntry(t, e.inbox(first), msg.ID)
	if got := e.inbox(second); len(got) != 0 {
		t.Fatalf("checksum match exposed %d entries", len(got))
	}
	onlyEntry(t, e.read(first), msg.ID)
}
