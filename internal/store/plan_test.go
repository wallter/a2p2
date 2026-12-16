package store

import (
	"context"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// queryPlan returns the detail lines of EXPLAIN QUERY PLAN for q, with
// every parameter bound to NULL.
func queryPlan(t *testing.T, s *Store, q string) []string {
	t.Helper()
	rows, err := s.db.Query(`EXPLAIN QUERY PLAN `+q, make([]any, strings.Count(q, "?"))...)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id, parent, notused int
		var d string
		if err := rows.Scan(&id, &parent, &notused, &d); err != nil {
			t.Fatal(err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// recordsStep matches a plan step over the records table, under its name
// or the alias t the withdraw guard uses: "SCAN records ..." or "SEARCH t
// USING [COVERING] INDEX name (room=? AND ...)".
var recordsStep = regexp.MustCompile(`^(SCAN|SEARCH) (records|t)\b.*?(?:\((.*)\))?$`)

// step is one expected plan step over records: the table or alias, and the
// key column its index constraint must name.
type step struct{ table, key string }

// M7 (perf 2026-11-25): the lookups made for every stored record (its
// dependants, whether it was withdrawn, what a withdraw drops) and for
// every message an inbox shows (what refers to it), and the reply and
// thread views, seek on the column they look up, so their cost is the
// number of matching records and not the size of the room's history.
// Before, each read every record of the room: the planner, which has no
// statistics, took the index of (room) that matched an ORDER BY or a
// (room, kind) index over the index of the looked-up key. Every step over
// records, including the withdraw guard's subquery, must be a SEARCH whose
// constraint names the key.
func TestPerRecordLookupsSeekOnTheirKeyNotOnTheWholeRoom(t *testing.T) {
	s, _ := openTest(t)
	sel := `SELECT ` + heldCols + ` FROM records `

	for _, c := range []struct {
		name, q string
		steps   []step
	}{
		{"dependants by ref", sel + whereDependantsByRef, []step{{"records", "ref"}}},
		{"dependants by parent", sel + whereDependantsByParent, []step{{"records", "parent"}}},
		{"withdraws of a message", sqlWithdrawsOf, []step{{"records", "ref"}}},
		{"trace record", traceRecord, []step{{"records", "id"}, {"t", "ref"}}},
		{"by ref", localSelect + whereByRef, []step{{"records", "ref"}}},
		{"branch start", branchStart, []step{{"records", "parent"}, {"records", "id"}}},
		{"branch after", branchAfter, []step{{"records", "parent"}, {"records", "id"}}},
		{"earlier positions", earlierPlaces, []step{{"records", "kind"}, {"t", "ref"}}},
		{"history start", historyStart, []step{{"records", "kind"}, {"t", "ref"}}},
		{"history before", historyBefore, []step{{"records", "kind"}, {"t", "ref"}}},
		{"full thread", fullThread, []step{{"records", "thread"}, {"t", "ref"}, {"records", "id"}, {"t", "ref"}}},
		{"thread start", threadStart, []step{{"records", "thread"}, {"records", "id"}}},
		{"thread after", threadAfter, []step{{"records", "thread"}, {"records", "id"}}},
		{"thread writers", threadWriters, []step{{"records", "thread"}, {"records", "id"}}},
		{"withdraw a message", sqlWithdrawMessage, []step{{"records", "id"}}},
		{"withdraw its replacements", sqlWithdrawReplaces, []step{{"records", "ref"}, {"t", "id"}}},
	} {
		plan := queryPlan(t, s, c.q)
		var got []step
		for _, st := range plan {
			m := recordsStep.FindStringSubmatch(st)
			if m == nil {
				continue
			}
			i := len(got)
			got = append(got, step{m[2], ""})
			if i >= len(c.steps) {
				t.Errorf("%s: unexpected step %q; plan %q", c.name, st, plan)
				continue
			}
			want := c.steps[i]
			if m[1] == "SCAN" || m[2] != want.table || !regexp.MustCompile(`\b`+want.key+`=`).MatchString(m[3]) {
				t.Errorf("%s: step %q is not a search of %s by %s; plan %q", c.name, st, want.table, want.key, plan)
			}
		}
		if len(got) != len(c.steps) {
			t.Errorf("%s: %d steps over records, want %d; plan %q", c.name, len(got), len(c.steps), plan)
		}
	}
}

// The lookups return what they did when they read the room in SQL order:
// the same records in the order of their positions (author, epoch, seq).
func TestRefParentAndThreadLookupsKeepThePositionOrder(t *testing.T) {
	s, _ := openTest(t)
	keys := []string{"c", "a", "b"}
	root := mk(t, testKey("a"), core.RecordFields{Epoch: "00000000000000f1", Text: "root"})
	wantOutcome(t, put(t, s, root, t0), OutcomeStored)
	reply := mk(t, testKey("b"), core.RecordFields{Epoch: "00000000000000f1", Parent: root.ID(), Thread: root.ID(), Text: "r"})
	wantOutcome(t, put(t, s, reply, t0), OutcomeStored)
	// Three authors, two epochs each, several positions: handled records
	// naming root, replies to root and to the reply, all in root's thread.
	for _, k := range keys {
		for _, ep := range []string{"00000000000000e2", "00000000000000e1"} {
			prev := ""
			for seq := int64(1); seq <= 4; seq++ {
				f := core.RecordFields{Epoch: ep, Seq: seq, Prev: prev, Thread: root.ID(), Text: "x"}
				switch seq % 4 {
				case 0:
					f = core.RecordFields{Epoch: ep, Seq: seq, Prev: prev, Kind: core.KindHandled, Ref: root.ID(), Agent: "bob"}
				case 1:
					f.Parent = root.ID()
				case 2:
					f.Parent = reply.ID()
				case 3:
					f = core.RecordFields{Epoch: ep, Seq: seq, Prev: prev, Kind: core.KindHandled, Ref: reply.ID(), Agent: "bob"}
				}
				r := mk(t, testKey(k), f)
				wantOutcome(t, put(t, s, r, t0), OutcomeStored)
				prev = r.ID()
			}
		}
	}
	ids := func(hs []Held) []string {
		var out []string
		for _, h := range hs {
			out = append(out, h.Record.ID())
		}
		return out
	}
	err := s.View(context.Background(), func(rd *Reader) error {
		for _, c := range []struct {
			name  string
			got   func() ([]Held, error)
			where string
			args  []any
		}{
			{"by ref root", func() ([]Held, error) { return rd.ByRef(testRoom, root.ID()) },
				`WHERE room = ? AND ref = ? ORDER BY author, epoch, seq`, []any{testRoom, root.ID()}},
			{"by ref reply", func() ([]Held, error) { return rd.ByRef(testRoom, reply.ID()) },
				`WHERE room = ? AND ref = ? ORDER BY author, epoch, seq`, []any{testRoom, reply.ID()}},
			{"by parent root", func() ([]Held, error) { return rd.ByParent(testRoom, root.ID()) },
				`WHERE room = ? AND parent = ? AND kind = 'message' ORDER BY author, epoch, seq`, []any{testRoom, root.ID()}},
			{"by parent reply", func() ([]Held, error) { return rd.ByParent(testRoom, reply.ID()) },
				`WHERE room = ? AND parent = ? AND kind = 'message' ORDER BY author, epoch, seq`, []any{testRoom, reply.ID()}},
			{"thread", func() ([]Held, error) { return rd.ByThread(testRoom, root.ID()) },
				`WHERE room = ? AND kind = 'message' AND (id = ? OR thread = ?) ORDER BY author, epoch, seq`,
				[]any{testRoom, root.ID(), root.ID()}},
			{"thread of a reply", func() ([]Held, error) { return rd.ByThread(testRoom, reply.ID()) },
				`WHERE room = ? AND kind = 'message' AND (id = ? OR thread = ?) ORDER BY author, epoch, seq`,
				[]any{testRoom, reply.ID(), reply.ID()}},
		} {
			got, err := c.got()
			if err != nil {
				return err
			}
			want, err := rd.query(c.where, c.args...)
			if err != nil {
				return err
			}
			if len(want) < 2 && c.name != "thread of a reply" {
				t.Errorf("%s: only %d records, the order is not tested", c.name, len(want))
			}
			if !reflect.DeepEqual(ids(got), ids(want)) {
				t.Errorf("%s:\n got %v\nwant %v", c.name, ids(got), ids(want))
			}
			for i := range got {
				if i < len(want) && (got[i].Reason != want[i].Reason || got[i].Effect != want[i].Effect ||
					!reflect.DeepEqual(got[i].Record.Header(), want[i].Record.Header())) {
					t.Errorf("%s: record %d differs", c.name, i)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Pruning rooms with undecided permissions and listing missing text
// must not scan all the signed stubs retained after expiry.
func TestPruningAndMissingTextSeekTheExpiryIndex(t *testing.T) {
	s, _ := openTest(t)
	for _, q := range []string{sqlExpireLive, sqlMissingPairs, sqlMissingBetween} {
		plan := strings.Join(queryPlan(t, s, q), "; ")
		if !strings.Contains(plan, "SEARCH records USING INDEX records_expiry (created") || strings.Contains(plan, "SCAN records") {
			t.Errorf("%s: want a date range in records_expiry, got %s", q, plan)
		}
	}
}

func TestPlainUnreadSeeksEachKeyAndReference(t *testing.T) {
	s, _ := openTest(t)
	plan := strings.Join(queryPlan(t, s, plainUnreadSQL(32)), "; ")
	t.Log(plan)
	if !strings.Contains(plan, "(agent=? AND room=? AND key=?)") || !strings.Contains(plan, "(room=? AND ref=?)") {
		t.Fatalf("missing point lookup: %s", plan)
	}
}

// Reading order breaks ties by seq and id. Reply recipients use stream
// position at equal timestamps, including the epoch before seq.
func TestThreadKeysPreserveBothOrdersAcrossStreams(t *testing.T) {
	s, _ := openTest(t)
	root := mk(t, testKey("root"), core.RecordFields{Agent: "root"})
	wantOutcome(t, put(t, s, root, t0), OutcomeStored)
	for _, author := range []string{"a", "b"} {
		for _, epoch := range []string{"00000000000000e2", "00000000000000e1"} {
			prev := ""
			for i, agent := range []string{"one", "two", "three"} {
				created := t0
				if i == 2 {
					created = t0.Add(time.Second)
				}
				r := mk(t, testKey(author), core.RecordFields{Epoch: epoch, Agent: agent + epoch[14:], Parent: root.ID(), Thread: root.ID(), Seq: int64(i + 1), Prev: prev, Created: created})
				wantOutcome(t, put(t, s, r, t0), OutcomeStored)
				prev = r.ID()
			}
		}
	}
	err := s.View(t.Context(), func(rd *Reader) error {
		hs, err := rd.ByThread(testRoom, root.ID())
		if err != nil {
			return err
		}
		before := rd.RecordsRead()
		sort.SliceStable(hs, func(i, j int) bool { return hs[i].Record.Fields().Created.After(hs[j].Record.Fields().Created) })
		var want, got []string
		for _, h := range hs {
			want = append(want, h.Record.Fields().Agent+"@"+h.Record.Author())
		}
		if err := rd.ThreadWriters(testRoom, root.ID(), func(author, agent string) { got = append(got, agent+"@"+author) }); err != nil {
			return err
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("writers %v, want %v", got, want)
		}
		ordered, err := rd.query(`WHERE room=? AND (thread=? OR id=?) ORDER BY created, author, seq, id`, testRoom, root.ID(), root.ID())
		if err != nil {
			return err
		}
		before += len(ordered)
		var p Place
		for i := 0; i <= len(ordered); i++ {
			var ids []string
			err := rd.WalkThreadIDs(testRoom, root.ID(), p, func(id string) (bool, error) { ids = append(ids, id); return true, nil })
			if err != nil || len(ids) != len(ordered)-i {
				t.Fatalf("after %d: %d ids: %v", i, len(ids), err)
			}
			for j, id := range ids {
				if id != ordered[i+j].Record.ID() {
					t.Fatalf("after %d: position %d: %s", i, j, id)
				}
			}
			if i < len(ordered) {
				p = PlaceOf(ordered[i].Record)
			}
		}
		if rd.RecordsRead() != before {
			t.Error("decoded whole records in a key-only lookup")
		}
		// History walks the same signed places in reverse. Check a
		// bounded page before every boundary, including identical times.
		p = Place{}
		for end := len(ordered); end >= 0; end-- {
			var page []ReadRecord
			err := rd.ReadHistory(testRoom, p, 3, func(r ReadRecord, referenced bool) {
				if referenced {
					t.Errorf("unexpected reference to %s", r.ID)
				}
				page = append(page, r)
			})
			if err != nil || len(page) != min(end, 3) {
				t.Fatalf("before %d: %d records: %v", end, len(page), err)
			}
			for i, r := range page {
				h := ordered[end-1-i]
				if r.ID != h.Record.ID() || r.Author != h.Record.Author() || !reflect.DeepEqual(r.Fields, h.Record.Fields()) {
					t.Fatalf("before %d: record %d differs from full decode", end, i)
				}
			}
			if end > 0 {
				p = PlaceOf(ordered[end-1].Record)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// An older reply can connect a newer descendant. An author who was
// never admitted cannot, even when the descendant is local.
func TestBranchKeysFollowAdmittedParentsBeforeSeeking(t *testing.T) {
	s, _ := openTest(t)
	root := mk(t, testKey("root"), core.RecordFields{Created: t0})
	mid := mk(t, testKey("mid"), core.RecordFields{Created: t0.Add(-time.Second), Thread: root.ID(), Parent: root.ID()})
	end := mk(t, testKey("end"), core.RecordFields{Created: t0.Add(time.Second), Thread: root.ID(), Parent: mid.ID()})
	wantOutcome(t, put(t, s, root, t0), OutcomeStored)
	wantOutcome(t, put(t, s, mid, t0), OutcomeStored)
	wantOutcome(t, put(t, s, end, t0), OutcomeStored)
	check := func(want ...string) {
		t.Helper()
		var got []string
		err := s.View(t.Context(), func(rd *Reader) error {
			return rd.WalkBranchIDs(testRoom, root.ID(), end.Author(), false, Place{ID: root.ID(), Created: t0, Author: root.Author(), Seq: root.Fields().Seq}, func(id string) (bool, error) {
				got = append(got, id)
				return true, nil
			})
		})
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v: %v", got, want, err)
		}
	}
	check(root.ID(), end.ID())
	for _, admitted := range []bool{false, true} {
		members := []RoomMember{{Node: root.Author(), Admitted: true}, {Node: mid.Author(), Admitted: admitted}}
		if err := s.ReplaceMembers(t.Context(), testRoom, members); err != nil {
			t.Fatal(err)
		}
		if admitted {
			check(root.ID(), end.ID())
		} else {
			check(root.ID())
		}
	}
}

func TestRecordRoomsUsesRoomAndRecordKeys(t *testing.T) {
	s, _ := openTest(t)
	for _, n := range []int{1, 200, 256} {
		plan := strings.Join(queryPlan(t, s, recordRoomsSQL(n)), "; ")
		t.Log(plan)
		if !strings.Contains(plan, "COVERING INDEX") || !strings.Contains(plan, "(room=? AND id=?)") {
			t.Fatalf("missing key lookup: %s", plan)
		}
	}
}

func TestRecordRoomsOnlyReturnsHeldLogRooms(t *testing.T) {
	s, _ := openTest(t)
	r := mk(t, testKey("writer"), core.RecordFields{})
	wantOutcome(t, put(t, s, r, t0), OutcomeStored)
	check := func(want string) {
		t.Helper()
		got, err := s.RecordRooms(t.Context(), []string{r.ID(), r.ID()[:8], r.ID()})
		if err != nil || got[r.ID()] != want || len(got) > 1 {
			t.Fatalf("rooms %v want %q: %v", got, want, err)
		}
	}
	check("")
	if _, err := s.db.Exec("UPDATE rooms SET create_id = 'held' WHERE id = ?", testRoom); err != nil {
		t.Fatal(err)
	}
	check(testRoom)
	if _, err := s.db.Exec("UPDATE rooms SET left_at = 1 WHERE id = ?", testRoom); err != nil {
		t.Fatal(err)
	}
	check("")
}

func TestMessagePrefixesSeekByRoomAndIDRange(t *testing.T) {
	s, _ := openTest(t)
	for _, q := range []string{messageIDsSQL, conflictingIDsSQL(1), conflictingIDsSQL(256)} {
		plan := strings.Join(queryPlan(t, s, q), "; ")
		t.Log(plan)
		if !strings.Contains(plan, "(room=? AND id>? AND id<?)") {
			t.Errorf("missing prefix range: %s", plan)
		}
	}
}

func TestMessagePrefixLimitAppliesPerHeldRoom(t *testing.T) {
	s, _ := openTest(t)
	ctx := t.Context()
	room := "r_11223344556677889900aabbccddeeff"
	if _, err := s.db.Exec("UPDATE rooms SET create_id = 'held' WHERE id = ?", testRoom); err != nil {
		t.Fatal(err)
	}
	if err := s.AddRoom(ctx, room, "other", "held", t0); err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{testRoom, room} {
		wantOutcome(t, put(t, s, mk(t, testKey("first"), core.RecordFields{Room: r}), t0), OutcomeStored)
	}
	check := func(crowded bool) {
		t.Helper()
		if err := s.View(ctx, func(rd *Reader) error {
			// An empty range prefix includes every message in this fixture.
			matches, hit, err := rd.MessageIDs(ctx, "", 2)
			if err != nil || hit != crowded || !hit && len(matches) != 2 {
				t.Fatalf("matches %v crowded %v: %v", matches, hit, err)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	check(false)
	wantOutcome(t, put(t, s, mk(t, testKey("second"), core.RecordFields{Room: room}), t0), OutcomeStored)
	check(true)
}

func TestRecipientReadsSeeksRegistrationsAndReadKeys(t *testing.T) {
	s, _ := openTest(t)
	for _, n := range []int{1, core.MaxTo} {
		plan := strings.Join(queryPlan(t, s, recipientReadsSQL(n)), "; ")
		t.Log(plan)
		if !strings.Contains(plan, "(agent=?)") || strings.Count(plan, "(agent=? AND room=? AND key=?)") != 2 {
			t.Fatalf("%d recipients: missing point lookup: %s", n, plan)
		}
	}
}

func TestCaughtUpSeeksWithinRoomAndAgent(t *testing.T) {
	s, _ := openTest(t)
	plan := strings.Join(queryPlan(t, s, caughtUp), "; ")
	for _, want := range []string{
		"SEARCH r ", "(agent=?)", "SEARCH levels ", "(agent=? AND room=?)",
		"SEARCH s ", "(room=?)", "SEARCH c ", "(agent=? AND room=? AND author=? AND epoch=?)",
		"SEARCH m ", "(room=? AND node=?)",
	} {
		if !strings.Contains(plan, want) {
			t.Fatalf("missing %s in %s", want, plan)
		}
	}
}
