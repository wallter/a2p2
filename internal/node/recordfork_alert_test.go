package node

import (
	"context"
	"maps"
	"slices"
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
	refused, out := put(bad, 1, "", "two")
	if out != store.OutcomeFork {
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
	// Evidence in the room listing does not make a hidden author's
	// record visible to message trace.
	if trace, err := e.s.Trace(ctx, b1.ID()); err == nil || len(trace.ConflictingIDs) > 0 {
		t.Fatalf("hidden author trace %+v: %v", trace, err)
	}
	rs, err := e.s.RoomList(ctx, "team")
	if err != nil || len(rs) != 1 || len(rs[0].Conflicts) != 2 || rs[0].MoreConflicts {
		t.Fatalf("after alert expiry: %+v %v", rs, err)
	}
	if c := rs[0].Conflicts[1]; c.Author != id || c.Seq != 1 || c.Epoch != "00000000000000e1" || c.Refused != refused.ID() || c.Held != b1.ID() || !c.At.Equal(first) {
		t.Fatalf("first conflict: %+v", c)
	}
	all, err := e.s.RoomList(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range all {
		if len(r.Conflicts) > 0 || r.MoreConflicts {
			t.Fatalf("overview returned evidence for %s", r.ID)
		}
	}
}

// Requirements: A4
func TestForkAlertsDistinguishMatchingPrefixesAndKeepRoomCounts(t *testing.T) {
	other, victim, s, room, _ := twinRoom(t)
	ctx := t.Context()
	now := *victim.clock
	add := func(key *core.PrivateKey, room, epoch string) {
		t.Helper()
		for i, text := range []string{"one", "two", "three"} {
			r, err := core.NewRecord(key, core.RecordFields{Room: room, Epoch: epoch, Seq: 1, Kind: core.KindMessage, Agent: "writer", Created: now, Text: text})
			if err != nil {
				t.Fatal(err)
			}
			v, err := r.Verified(testKeys)
			if err != nil {
				t.Fatal(err)
			}
			got, err := victim.st.PutRecord(ctx, v, store.PutOpts{Now: now, MayRead: true})
			want := store.OutcomeFork
			if i == 0 {
				want = store.OutcomeStored
			}
			if err != nil || got != want {
				t.Fatalf("record %d: %v %v", i, got, err)
			}
		}
	}
	second, err := s.CreateRoom(ctx, "second")
	if err != nil {
		t.Fatal(err)
	}
	add(other.key, room, "00000000000000e1")
	add(victim.key, room, "00000000000000e1")
	add(victim.key, room, "00000000000000e2")
	add(victim.key, second.ID, "00000000000000e1")
	page, err := s.PageStatus(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	counts := page.Status.RecordForks
	if len(counts) != 2 || counts[room] != 3 || counts[second.ID] != 1 {
		t.Fatalf("counts: %v", counts)
	}
	full, err := s.Status(ctx)
	if err != nil || !maps.Equal(counts, full.RecordForks) {
		t.Fatalf("status counts: %v %v", full.RecordForks, err)
	}
	peers, err := s.PeerStatus(ctx)
	if err != nil || len(peers.RecordForks) != 0 {
		t.Fatalf("peer discovery: %v %v", peers.RecordForks, err)
	}
	alerts := forkAlerts(t, s)
	if len(alerts) != 3 || !slices.Equal(page.Alerts, alerts) {
		t.Fatalf("page %+v, alerts %+v", page.Alerts, alerts)
	}
	ids := map[string]bool{}
	for _, a := range alerts {
		if ids[a.ID] {
			t.Fatalf("duplicate alert %q", a.ID)
		}
		ids[a.ID] = true
		author := victim.id
		if a.Room == room && strings.Contains(a.Text, "at 1 position ") {
			author = other.id
		}
		if a.ID != "rf-"+a.Room+"-"+author || !strings.Contains(a.Text, "("+author+")") {
			t.Fatalf("ambiguous author: %+v", a)
		}
	}
	*victim.clock = now.Add(RecordForkAlertFor)
	page, err = s.PageStatus(ctx, nil)
	if err != nil || len(page.Alerts) != 0 || !maps.Equal(page.Status.RecordForks, counts) {
		t.Fatalf("after expiry: %v %+v %v", page.Status.RecordForks, page.Alerts, err)
	}
}

// Requirements: A4
func TestForkAlertsCheckMembershipPublishedAfterRoomList(t *testing.T) {
	e := newSurf(t)
	room, err := e.s.CreateRoom(t.Context(), "team")
	if err != nil {
		t.Fatal(err)
	}
	r := e.s.r
	st, err := r.State(room.ID)
	if err != nil {
		t.Fatal(err)
	}
	author := "01234567" + strings.Repeat("a", 56)
	twin := author[:8] + strings.Repeat("b", 56)
	report := roomReport{rooms: []RoomInfo{room}, forks: map[string][]store.ForkAuthor{
		room.ID: {{Author: author, Positions: 1, Newest: e.s.m.now()}},
	}}
	st.Members = append(slices.Clone(st.Members), twin)
	r.setState(room.ID, &st)
	alerts, err := r.alertsForRooms(t.Context(), report)
	if err != nil || len(alerts) != 1 || !strings.Contains(alerts[0].Text, "("+author+")") {
		t.Fatalf("updated membership: %+v %v", alerts, err)
	}
}
