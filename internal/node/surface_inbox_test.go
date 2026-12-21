package node

import (
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

func TestAnIdleWaitScansOnce(t *testing.T) {
	for _, c := range []struct {
		name string
		opts InboxOpts
		gap  bool
		th   bool
	}{
		{name: "missing stream", gap: true},
		{name: "missing stream, marked", opts: InboxOpts{Mark: true}, gap: true},
		{name: "thread", th: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := newSurf(t)
			writer, reader := e.agent("writer"), e.agent("reader")
			e.level(reader, "", store.LevelAll)
			o := c.opts
			o.Wait = 3 * time.Second
			root := e.send(SendInput{Agent: writer, Text: "root", To: []string{reader}})
			e.read(reader)
			if c.th {
				o.Thread = root.ID
			}
			if c.gap {
				room := e.s.LocalRoom()
				_, err := e.st.Exchange(t.Context(), room, 0, func(tx *store.Tx) error {
					return tx.NoteKnown(room, "peer", e.s.m.ID, map[string]int64{"0000000000000001": 2}, time.Now())
				})
				if err != nil {
					t.Fatal(err)
				}
				v, err := e.s.Inbox(t.Context(), reader, "", InboxOpts{})
				if err != nil || len(v.Waiting) != 1 {
					t.Fatalf("waiting = %+v, %v", v.Waiting, err)
				}
			}
			looks := e.looks()
			v, err := e.s.Inbox(t.Context(), reader, "", o)
			if err != nil || len(v.Entries) != 0 || v.Unread != 0 || v.ThreadNew {
				t.Fatalf("idle wait returned %+v, %v", v, err)
			}
			if n := looks.Load(); n != 1 {
				t.Fatalf("an idle wait of %v scanned %d times, want 1", o.Wait, n)
			}
		})
	}
}

func TestAReplyWakesAThreadWaitAtOnce(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	writer, reader := e.agent("writer"), e.agent("reader")
	root := e.send(SendInput{Agent: writer, Text: "root", To: []string{reader}})
	e.read(reader)
	waiting, _ := e.armOpts(reader, InboxOpts{Thread: root.ID})
	began := time.Now()
	e.send(SendInput{Agent: writer, Text: "reply", ReplyTo: root.ID})
	select {
	case r := <-waiting.ch:
		if r.err != nil || !r.v.ThreadNew {
			t.Fatalf("thread wait returned %+v, %v", r.v, r.err)
		}
		if d := r.at.Sub(began); d > 500*time.Millisecond {
			t.Fatalf("a reply took %v to wake the thread wait", d)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a reply did not wake the thread wait")
	}
}
