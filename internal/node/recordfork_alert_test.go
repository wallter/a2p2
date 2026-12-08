package node

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func forkAlerts(t *testing.T, s *Surface) []Alert {
	t.Helper()
	as, err := s.Alerts(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []Alert
	for _, a := range as {
		if a.Kind == AlertFork {
			out = append(out, a)
		}
	}
	return out
}

// Fork evidence in an author's record stream raises one alert per author
// machine and room, derived from the evidence, naming the machine and the
// number of positions, for 24 hours after the newest evidence. An author
// without a fork raises none.
//
// Requirements: A4
func TestRecordStreamForkRaisesAlertForADay(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	e := &surfEnv{t: t, path: t.TempDir() + "/a2p2.db", key: newSurf(t).key, now: func() time.Time { return now }}
	e.open()
	room, err := e.s.CreateRoom(ctx, "team")
	if err != nil {
		t.Fatal(err)
	}
	bad, good := derive(append(make([]byte, 31), 41)), derive(append(make([]byte, 31), 42))
	put := func(k *core.PrivateKey, seq int64, prev, text string) (*core.VerifiedRecord, store.Outcome) {
		t.Helper()
		rec, err := core.NewRecord(k, core.RecordFields{Room: room.ID, Epoch: "00000000000000e1", Seq: seq, Prev: prev,
			Kind: core.KindMessage, Agent: "x", Created: now, Text: text})
		if err != nil {
			t.Fatal(err)
		}
		v, err := rec.Verified(testKeys)
		if err != nil {
			t.Fatal(err)
		}
		out, err := e.st.PutRecord(ctx, v, store.PutOpts{Now: now, MayRead: true})
		if err != nil {
			t.Fatal(err)
		}
		return v, out
	}
	b1, _ := put(bad, 1, "", "one")
	g1, _ := put(good, 1, "", "good one")
	if as := forkAlerts(t, e.s); len(as) != 0 {
		t.Fatalf("alert before any fork: %+v", as)
	}
	if _, out := put(bad, 1, "", "two"); out != store.OutcomeFork {
		t.Fatalf("outcome %s, want fork", out)
	}
	first := now
	now = now.Add(6 * time.Hour) // the second position's evidence is newer
	put(bad, 2, b1.ID(), "next")
	if _, out := put(bad, 2, b1.ID(), "next, differently"); out != store.OutcomeFork {
		t.Fatalf("outcome %s, want fork", out)
	}
	as := forkAlerts(t, e.s)
	id := b1.Author()
	if len(as) != 1 || as[0].Room != room.ID || !strings.Contains(as[0].Text, "("+short(id)+")") ||
		!strings.Contains(as[0].Text, "at 2 positions in room "+Isolate("team")) || !strings.Contains(as[0].Text, "its key may be stolen") ||
		strings.Contains(as[0].Text, short(g1.Author())) {
		t.Fatalf("fork alerts %+v", as)
	}
	now = first.Add(RecordForkAlertFor + time.Minute) // past the oldest evidence's day, not the newest's
	if as := forkAlerts(t, e.s); len(as) != 1 {
		t.Fatalf("alert gone before 24 hours: %+v", as)
	}
	now = first.Add(6*time.Hour + RecordForkAlertFor)
	if as := forkAlerts(t, e.s); len(as) != 0 {
		t.Fatalf("alert after 24 hours: %+v", as)
	}
}
