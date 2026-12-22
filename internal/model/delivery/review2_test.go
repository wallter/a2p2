package delivery

import (
	"errors"
	"testing"
)

func TestOnlyAnAgentShownTheTextMayReportHandled(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	ask := must(w.Send("A", "a", Msg{Body: "all: confirm", AskHandled: true}))
	pull(t, w, "B", "A")
	must(w.Admit("N", "B", false, "n"))
	pull(t, w, "N", "B")
	if _, err := w.Handle("N", "n", ask); !errors.Is(err, ErrNotAllow) {
		t.Fatalf("N reported handling a message it was never shown: %v", err)
	}
	if _, err := w.Handle("B", "b", ask); !errors.Is(err, ErrNotAllow) {
		t.Fatalf("B reported handling before being shown it: %v", err)
	}
	read(t, w, "B")
	must(w.Handle("B", "b", ask))
}

func TestRestartAfterFetchingBothBranchesLinksToBoth(t *testing.T) {
	t.Parallel()
	w := room("A", "B", "C")
	empty := w.Backup("A")
	m1 := send(t, w, "A", "C", "m1")
	pull(t, w, "B", "A")
	w.Restore("A", empty)
	m2 := send(t, w, "A", "C", "m2")
	pull(t, w, "A", "B")
	w.Crash("A")
	m3 := send(t, w, "A", "C", "m3")
	pull(t, w, "C", "B")
	read(t, w, "C")
	pull(t, w, "C", "A")
	es := read(t, w, "C")
	late := map[RecordID]bool{}
	for _, e := range es {
		late[e.Record] = e.Late
	}
	if !late[m2] || late[m3] {
		t.Fatalf("late: m2 %v (want true: beside m1), m3 %v (want false: after both)", late[m2], late[m3])
	}
	_ = m1
}

func TestTextExpiredHereStaysExpiredWhenTheClockIsSetBack(t *testing.T) {
	t.Parallel()
	w := room("A", "C")
	m := send(t, w, "A", "C", "x")
	pull(t, w, "C", "A")
	w.Advance(25 * Day)
	w.SetSkew("C", 6*Day)
	w.SetSkew("C", 0)
	pull(t, w, "C", "A")
	c := w.Machine("C")
	if h := c.get(m); h.dropped != Expired || !c.reasonHolds(h, w.Now) {
		t.Fatalf("C holds %v; want expired, and recorded as evidence", h.dropped)
	}
	wantTexts(t, read(t, w, "C"), "expired:")
}

func TestTextThePullerWillRefuseIsNeverOfferedAndCannotStarveAnotherStream(t *testing.T) {
	t.Parallel()
	w := room("A", "Z", "B", "C")
	w.tamper = func(srv MachineID, it wire) wire {
		it.body, it.hasBody = "", false
		return it
	}
	send(t, w, "A", "C", "a1")
	pull(t, w, "C", "A")
	w.tamper = nil
	w.Advance(25 * Day)
	w.SetSkew("C", 6*Day)
	send(t, w, "Z", "C", "z1")
	pull(t, w, "B", "A")
	pull(t, w, "B", "Z")
	w.Sleep("A")
	w.Sleep("Z")
	for i := 0; i < 3; i++ {
		r := must(w.Pull("C", "B", PullOpt{Limit: 1}))
		if r.Sent != r.Stored {
			t.Fatalf("pull %d: %+v, a slot spent on something refused", i, r)
		}
	}
	wantTexts(t, read(t, w, "C"), "expired: shown:z1")
}

func TestReplacementWinnerIsTheSameForEveryArrivalOrder(t *testing.T) {
	t.Parallel()
	w := room("A", "B")
	m := send(t, w, "A", "B", "v0")
	pull(t, w, "B", "A")
	bk := w.Backup("A")
	w.SetSkew("A", 2*Day)
	r1 := must(w.Replace("A", "a", m, "R1"))
	w.SetSkew("A", 0)
	r2 := must(w.Replace("A", "a", m, "R2"))
	pull(t, w, "B", "A")
	w.Restore("A", bk)
	w.SetSkew("A", 1*Day)
	r3 := must(w.Replace("A", "a", m, "R3"))
	pull(t, w, "B", "A")
	b := w.Machine("B")
	recs := map[RecordID]*held{}
	for _, id := range []RecordID{m, r1, r2, r3} {
		recs[id] = b.get(id)
	}
	want := ""
	for _, order := range [][]RecordID{{r1, r2, r3}, {r1, r3, r2}, {r3, r1, r2}, {r2, r3, r1}, {r3, r2, r1}, {r2, r1, r3}} {
		x := room("X")
		mx := x.Machine("X")
		mx.insert(recs[m].rec, recs[m].body, true, w.Now)
		for _, id := range order {
			mx.insert(recs[id].rec, recs[id].body, true, w.Now)
		}
		text, _, _ := mx.currentText(mx.get(m))
		if want == "" {
			want = text
		}
		if text != want {
			t.Fatalf("arrival order %v gives %q, another gives %q", order, text, want)
		}
	}
	if want != "R2" {
		t.Fatalf("winner %q, want R2 (the longest chain of replacements)", want)
	}
}

func TestThreadAndBranchDropExpiredTextThemselves(t *testing.T) {
	t.Parallel()
	w := room("A", "C")
	root := must(w.Send("A", "a", Msg{Body: "old"}))
	pull(t, w, "C", "A")
	w.Machine("C").Skew = 31 * Day
	for _, es := range [][]Entry{w.Thread("C", root), w.Branch("C", root)} {
		if len(es) != 1 || es[0].Kind != ExpiredNotice {
			t.Fatalf("shown %s", texts(es))
		}
	}
}

func TestLateMeansAfterAConfirmedRecordItDoesNotFollowNotAfterAnUnconfirmedShow(t *testing.T) {
	t.Parallel()
	w := room("A", "C")
	empty := w.Backup("A")
	send(t, w, "A", "C", "m1")
	pull(t, w, "C", "A")
	must(w.Inbox("C", "c"))
	w.Restore("A", empty)
	send(t, w, "A", "C", "m2")
	pull(t, w, "C", "A")
	es := read(t, w, "C")
	if len(es) != 2 || es[0].Late || !es[1].Late {
		t.Fatalf("listing %s: want the second of two unordered branches marked late, the first not", texts(es))
	}
}
