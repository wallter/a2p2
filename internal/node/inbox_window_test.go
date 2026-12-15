package node

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func BenchmarkInboxWindow(b *testing.B) {
	e := newSurf(b)
	a, reader := e.agent("alice"), e.agent("bob")
	root := e.send(SendInput{Agent: a, Text: "The original question has a long enough parent preview to trim"})
	for i := 1; i < 512; i++ {
		e.send(SendInput{Agent: a, ReplyTo: root.ID, To: []string{reader}, Text: fmt.Sprintf("update %d", i)})
	}
	for _, n := range []int{5, 50, 200} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			for b.Loop() {
				v, err := e.s.Inbox(b.Context(), reader, "", InboxOpts{Limit: n})
				if err != nil || len(v.Entries) != n || v.More != 512-n {
					b.Fatalf("got %d + %d, %v", len(v.Entries), v.More, err)
				}
			}
		})
	}
}

// Compare with the full walk before any filtering, room merging or sizing.
func TestInboxWindowMatchesFullRead(t *testing.T) {
	e := newSurf(t)
	ctx := t.Context()
	a, b, reader := e.agent("alice"), e.agent("ben"), e.agent("reader")
	room, err := e.s.CreateRoom(ctx, "other")
	if err != nil {
		t.Fatal(err)
	}
	rooms := []string{room.ID, e.s.local}
	var ids []string
	for i := range 48 {
		in := SendInput{Agent: []string{a, a, b, b}[i%4], Room: rooms[i%2], To: []string{reader}, Text: fmt.Sprintf("%s item %d", []string{"note", "\u3000ready:", "ready"}[i%3], i)}
		if i >= 2 {
			in.ReplyTo = ids[i%2]
		}
		ids = append(ids, e.send(in).ID)
	}
	e.send(SendInput{Agent: a, Room: room.ID, Replaces: ids[4], Text: "ready: revised"})
	e.send(SendInput{Agent: b, Room: room.ID, Replaces: ids[6]})
	receipts := map[string]string{}
	for _, o := range []InboxOpts{
		{Limit: 1}, {Limit: 3, First: []string{"ready"}}, {Limit: 7, From: []string{a}, After: ids[3]},
		{Limit: 10, MaxBytes: 512, Size: func(v InboxView) int { return 200*len(v.Entries) + v.More }},
		{Limit: 5, First: []string{"none"}}, {Limit: MaxInboxLimit},
	} {
		full, err := e.s.inbox(ctx, "reader", "", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		f, err := e.s.filter(ctx, o, "")
		if err != nil {
			t.Fatal(err)
		}
		full.Entries = f.narrow(full.Entries, nil)
		want, err := e.s.pageOf(ctx, o, full, o.Limit, false)
		if err != nil {
			t.Fatal(err)
		}
		got, err := e.s.Inbox(ctx, reader, "", o)
		if err != nil || got.More != want.More || !slices.EqualFunc(got.Entries, want.Entries, func(a, b Entry) bool { return reflect.DeepEqual(a, b) }) {
			t.Fatalf("%+v: got %d + %d, want %d + %d, err %v", o, len(got.Entries), got.More, len(want.Entries), want.More, err)
		}
		for _, m := range want.Entries {
			receipts[m.Key] = m.Version
		}
		err = e.st.View(ctx, func(rd *store.Reader) error {
			seen := map[string]string{}
			for _, id := range rooms {
				got, err := rd.Receipts("reader", id)
				if err != nil {
					return err
				}
				maps.Copy(seen, got)
			}
			if !maps.Equal(seen, receipts) {
				return fmt.Errorf("after %+v: got %d receipts, want %d", o, len(seen), len(receipts))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestInboxWindowKeepsOldestAndAllMachineKeys(t *testing.T) {
	w := newInboxWindow(inboxFilter{first: []string{"ready"}}, 3)
	var es []Entry
	for i := 100; i > 0; i-- {
		es = w.add(es, Entry{Kind: EntryMessage, Text: "ready", Created: time.Unix(int64(i), 0), Seq: int64(i), FromNode: fmt.Sprint(i)})
		if len(es) >= 2*w.limit {
			t.Fatal("kept a full extra batch")
		}
	}
	es = w.add(es, Entry{Kind: EntryMessage, Text: "skip", To: []core.Addressee{{Node: "filtered"}}})
	es = w.trim(es)
	if len(es) != 3 || es[0].Seq != 1 || es[1].Seq != 2 || es[2].Seq != 3 || w.more != 97 || !w.nodes["100"] || !w.nodes["filtered"] {
		t.Fatalf("kept %d + %d, keys %d", len(es), w.more, len(w.nodes))
	}
}
