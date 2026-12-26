package store

import (
	"context"
	"database/sql"
	"maps"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/wire"
)

// datesRig is a store that reports of two peers about two rooms come to.
type datesRig struct {
	t     *testing.T
	s     *Store
	path  string
	rooms []string
	other *sql.DB // another connection, which sees commits only
}

func newDatesRig(t *testing.T) *datesRig {
	s, path := openTest(t)
	r := &datesRig{t: t, s: s, path: path, rooms: []string{testRoom, "r_other"}}
	if err := s.AddRoom(t.Context(), r.rooms[1], "other", "c", t0); err != nil {
		t.Fatal(err)
	}
	var err error
	if r.other, err = sql.Open("sqlite", fileURI(path)+"?mode=ro"); err != nil {
		t.Fatal(err)
	}
	r.other.SetMaxOpenConns(1)
	t.Cleanup(func() { r.other.Close() })
	return r
}

func (r *datesRig) report(room, peer, digest string, at time.Time) {
	r.t.Helper()
	if _, err := r.s.Exchange(r.t.Context(), room, 0, func(tx *Tx) error {
		return tx.Observe(room, peer, at, []Observation{{Author: "author", Digest: digest}, {Log: &PeerLog{Heads: []string{"h"}}}})
	}); err != nil {
		r.t.Fatal(err)
	}
}

func (r *datesRig) round(digest string, at time.Time) {
	r.t.Helper()
	for _, room := range r.rooms {
		for _, peer := range []string{"p", "q"} {
			r.report(room, peer, digest, at)
		}
	}
}

func (r *datesRig) commits() (v int64) {
	r.t.Helper()
	if err := r.other.QueryRow(`PRAGMA data_version`).Scan(&v); err != nil {
		r.t.Fatal(err)
	}
	return v
}

// heard is the last contact of each peer and about each room, as readers see it.
func (r *datesRig) heard() map[string]time.Time {
	r.t.Helper()
	out := map[string]time.Time{}
	if err := r.s.View(r.t.Context(), func(rd *Reader) error {
		peers, err := rd.LastHeard()
		if err != nil {
			return err
		}
		one, err := rd.LastHeard("q")
		if err != nil || len(one) > 1 || !one["q"].Equal(peers["q"]) {
			r.t.Errorf("asked for one: %v, for all: %v; %v", one, peers, err)
		}
		rooms, err := rd.RoomContact()
		maps.Copy(out, peers)
		maps.Copy(out, rooms)
		return err
	}); err != nil {
		r.t.Fatal(err)
	}
	return out
}

func (r *datesRig) wantAll(at time.Time, when string) {
	r.t.Helper()
	got := r.heard()
	for _, name := range append([]string{"p", "q"}, r.rooms...) {
		if !got[name].Equal(at) {
			r.t.Errorf("%s: %s was heard at %v, want %v", when, name, got[name], at)
		}
	}
}

func (r *datesRig) reopen() {
	r.t.Helper()
	s, err := OpenTest(r.path)
	if err != nil {
		r.t.Fatal(err)
	}
	r.s = s
	r.t.Cleanup(func() { s.Close() })
}

func TestReportsThatSayTheSameWriteNothingAndTheirDateIsKnown(t *testing.T) {
	t.Parallel()
	r := newDatesRig(t)
	r.round("d", t0)
	was := r.commits()
	at := t0
	for range 4 {
		at = at.Add(time.Minute)
		r.round("d", at)
		r.wantAll(at, "while idle")
	}
	if r.commits() != was {
		t.Fatal("reports that say the same were written")
	}
	at = t0.Add(datesKept)
	r.round("d", at)
	if n := r.commits() - was; n != 1 {
		t.Fatalf("after %v the dates took %d commits, want one", datesKept, n)
	}
	r.wantAll(at, "after they were written")
	r.round("news", at.Add(time.Second))
	if r.commits() == was+1 {
		t.Fatal("a report with news was not written")
	}
	r.wantAll(at.Add(time.Second), "with news")
	r.round("news", t0) // the clock was set back
	r.report(testRoom, "p", "older", t0)
	if err := r.s.View(t.Context(), func(rd *Reader) error {
		obs, err := rd.Observed(testRoom, "p")
		if len(obs) != 2 || !obs[0].At.Equal(t0) || !obs[1].At.Equal(t0) {
			t.Errorf("a report dated before the last one has the dates %v", obs)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestTheDatesOfReportsOutliveACleanStopAndLoseMinutesInACrash(t *testing.T) {
	t.Parallel()
	r := newDatesRig(t)
	r.round("d", t0)
	r.round("d", t0.Add(time.Minute))
	crashed, err := OpenTest(r.path) // sees what a crash would leave
	if err != nil {
		t.Fatal(err)
	}
	live := r.s
	r.s = crashed
	r.wantAll(t0, "after a crash")
	crashed.Close()
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	r.reopen()
	r.wantAll(t0.Add(time.Minute), "after a clean stop")
}

func TestARoomLeftAndAPeerGoneAreNoContactAnyMore(t *testing.T) {
	t.Parallel()
	r := newDatesRig(t)
	r.round("d", t0)
	r.round("d", t0.Add(time.Minute))
	if _, err := r.s.Exchange(t.Context(), testRoom, 0, func(tx *Tx) error {
		// The same report as before, from a machine that is a member no more.
		if err := tx.Observe(testRoom, "q", t0.Add(2*time.Minute), []Observation{{Author: "author", Digest: "d"}}); err != nil {
			return err
		}
		return tx.DropReports(testRoom, []string{"p"}, t0)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.LeaveRoom(context.Background(), r.rooms[1], t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	got := r.heard()
	if len(got) != 2 || !got["p"].Equal(t0.Add(time.Minute)) || !got[testRoom].Equal(t0.Add(time.Minute)) {
		t.Fatalf("heard %v, want only p, in the first room", got)
	}
}

func TestAReportWithNewsKeepsItsDateWhenTheOldOnesAreWritten(t *testing.T) {
	t.Parallel()
	r := newDatesRig(t)
	r.round("d", t0)
	r.round("d", t0.Add(4*time.Minute)) // in memory
	at := t0.Add(datesKept)
	r.report(testRoom, "p", "news", at) // and time to write the dates
	r.reopen()
	if err := r.s.View(t.Context(), func(rd *Reader) error {
		obs, err := rd.Observed(testRoom, "p")
		for _, o := range obs {
			if o.Author == "author" && (!o.At.Equal(at) || o.Digest != "news") {
				t.Errorf("%s, dated %v, want %v", o.Digest, o.At, at)
			}
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAStreamThatAPeerStillReportsIsNotForgottenByItsDateOnTheDisk(t *testing.T) {
	t.Parallel()
	r := newDatesRig(t)
	report := func(at time.Time) {
		t.Helper()
		d := []wire.StreamDetail{{E: "e", C: 7}}
		if _, err := r.s.Exchange(t.Context(), testRoom, 0, func(tx *Tx) error {
			if err := tx.Observe(testRoom, "p", at, []Observation{{Author: "author", Digest: "d", Detail: d}}); err != nil {
				return err
			}
			return tx.NoteKnown(testRoom, "p", "author", map[string]int64{"e": 7}, at)
		}); err != nil {
			t.Fatal(err)
		}
	}
	report(t0)
	r.report("r_other", "q", "d", t0.Add(24*time.Hour-time.Minute)) // writes the dates
	report(t0.Add(24 * time.Hour))                                  // the same: memory only
	if _, err := r.s.Exchange(t.Context(), testRoom, 0, func(tx *Tx) error {
		return tx.DropReports(testRoom, []string{"p"}, t0.Add(time.Hour))
	}); err != nil {
		t.Fatal(err)
	}
	var known int64
	if err := r.s.db.QueryRow(`SELECT known FROM streams WHERE room = ? AND author = 'author'`, testRoom).Scan(&known); err != nil || known != 7 {
		t.Fatalf("known %d, %v", known, err)
	}
}
