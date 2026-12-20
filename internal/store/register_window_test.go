package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

func TestTheNewestRecordsAreReadBySeekingOnTheRowid(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	plan := queryPlan(t, s, sqlNewestMessages)
	var seek bool
	for _, st := range plan {
		if strings.HasPrefix(st, "SCAN records") || strings.Contains(st, "TEMP B-TREE") {
			t.Fatalf("plan %q", plan)
		}
		seek = seek || strings.HasPrefix(st, "SEARCH records USING INTEGER PRIMARY KEY (rowid>?)")
	}
	if !seek {
		t.Fatalf("plan %q does not seek on the rowid", plan)
	}
}

func TestEachStreamsCursorStartsJustBeforeItsOwnFirstBrief(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	ctx := context.Background()
	self := nodeOf(testKey("self"))
	agents := []string{"ag0", "ag1", "ag2", "ag3"}
	var to []core.Addressee
	for _, a := range agents {
		to = append(to, core.Addressee{Node: self, Agent: a})
	}
	const streams, length = 16, 20
	for i := 0; i < streams; i++ {
		k := testKey(fmt.Sprint("stream ", i))
		prev := ""
		for n := int64(1); n <= length; n++ {
			f := core.RecordFields{Seq: n, Prev: prev}
			if n == int64(i+2) {
				f.To = to
			}
			r := mk(t, k, f)
			wantOutcome(t, put(t, s, r, t0), OutcomeStored)
			prev = r.ID()
		}
	}
	for _, a := range agents {
		if _, err := s.Register(ctx, self, a, t0); err != nil {
			t.Fatal(err)
		}
		for _, c := range snapshot(t, s, a).Cursors {
			var i int
			for i = 0; i < streams && nodeOf(testKey(fmt.Sprint("stream ", i))) != c.Author; i++ {
			}
			if want := (Cursor{c.Author, c.Epoch, length, int64(i + 1), int64(i + 1)}); c != want {
				t.Fatalf("%s, stream %d: cursor %+v, want %+v", a, i, c, want)
			}
		}
	}
}

func bulkStream(t *testing.T, s *Store, tmpl, brief string, from, to, at int64) {
	t.Helper()
	_, err := s.db.Exec(`WITH RECURSIVE c(n) AS (SELECT ? UNION ALL SELECT n + 1 FROM c WHERE n < ?)
		INSERT INTO records (room, id, author, epoch, seq, kind, ref, parent, thread, agent, created, hdr, sig, body, reason, effect)
		SELECT t.room, t.id || '-' || c.n, t.author, t.epoch, c.n, t.kind, t.ref, t.parent, t.thread, t.agent, t.created,
			CASE WHEN c.n = ? THEN (SELECT hdr FROM records WHERE id = ?) ELSE t.hdr END, t.sig, t.body, t.reason, t.effect
		FROM c, records t WHERE t.id = ?`, from, to, at, brief, tmpl)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE streams SET contig = ? WHERE room = ?`, to, testRoom); err != nil {
		t.Fatal(err)
	}
}

func TestRegisteringReadsOnlyTheNewestRecordsWhateverTheHistory(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	ctx := context.Background()
	self := nodeOf(testKey("self"))
	a := testKey("a")
	var prev, tmpl string
	var briefs []string
	for i := int64(1); i <= 10; i++ {
		f := core.RecordFields{Seq: i, Prev: prev}
		switch i {
		case 9:
			f.To = []core.Addressee{{Node: self, Agent: "erin"}}
		case 10:
			f.To = []core.Addressee{{Node: self, Agent: "dave"}}
		}
		r := mk(t, a, f)
		wantOutcome(t, put(t, s, r, t0), OutcomeStored)
		prev = r.ID()
		if i == 8 {
			tmpl = r.ID()
		}
		if i >= 9 {
			briefs = append(briefs, r.ID())
		}
	}
	s.registerWindow = 500
	const total = 2000
	const insideBrief = 1900
	bulkStream(t, s, tmpl, briefs[0], 11, total, insideBrief)
	if _, err := s.Register(ctx, self, "carol", t0); err != nil {
		t.Fatal(err)
	}
	before := agentSnapshot(t, s, "carol")
	var decoded []int
	s.seedAddressedHook = func(n int) { decoded = append(decoded, n) }
	defer func() { s.seedAddressedHook = nil }()
	for _, agent := range []string{"dave", "erin"} {
		at := time.Now()
		if _, err := s.Register(ctx, self, agent, t0); err != nil {
			t.Fatal(err)
		}
		t.Logf("registering %s with %d records held took %v", agent, total, time.Since(at))
	}
	if !reflect.DeepEqual(decoded, []int{s.registerWindow, s.registerWindow}) {
		t.Fatalf("decoded %v headers, want %d each", decoded, s.registerWindow)
	}
	e1 := "00000000000000e1"
	if got := agentSnapshot(t, s, "dave").Cursors; !reflect.DeepEqual(got, []Cursor{{nodeOf(a), e1, total, total, total}}) {
		t.Fatalf("dave: %+v", got)
	}
	if got := agentSnapshot(t, s, "erin").Cursors; !reflect.DeepEqual(got, []Cursor{{nodeOf(a), e1, total, insideBrief - 1, insideBrief - 1}}) {
		t.Fatalf("erin: %+v", got)
	}
	if after := agentSnapshot(t, s, "carol"); !reflect.DeepEqual(after, before) {
		t.Fatalf("carol's state changed:\n%+v\n%+v", before, after)
	}
}

type agentDump struct {
	Streams      []string
	RecordDigest [32]byte
	Cursors      []Cursor
	Reads        []Read
	Heads        map[string][]string
}

func agentSnapshot(t *testing.T, s *Store, agent string) agentDump {
	t.Helper()
	var d agentDump
	err := s.View(context.Background(), func(rd *Reader) error {
		ss, err := rd.Streams(testRoom)
		if err != nil {
			return err
		}
		for _, st := range ss {
			d.Streams = append(d.Streams, fmt.Sprintf("%s.%s:%d:%s", st.Author[:8], st.Epoch, st.Contig, st.First.Record.ID()))
		}
		rows, err := rd.tx.Query(`SELECT id, reason, effect, body FROM records WHERE room = ? ORDER BY author, epoch, seq, id`, testRoom)
		if err != nil {
			return err
		}
		h := sha256.New()
		var id, reason, effect string
		var body sql.RawBytes
		for rows.Next() {
			if err := rows.Scan(&id, &reason, &effect, &body); err != nil {
				rows.Close()
				return err
			}
			fmt.Fprintf(h, "%s\x00%s\x00%s\x00%d\x00", id, reason, effect, len(body))
			_, _ = h.Write(body)
			_, _ = h.Write([]byte{0})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		copy(d.RecordDigest[:], h.Sum(nil))
		if d.Cursors, err = rd.Cursors(agent, testRoom); err != nil {
			return err
		}
		if d.Reads, err = rd.Reads(agent, testRoom); err != nil {
			return err
		}
		d.Heads, err = rd.ReadHeads(agent, testRoom)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return d
}
