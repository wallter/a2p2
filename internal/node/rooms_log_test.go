package node

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

func TestIngressFailureLeavesTheRoomAsItWasAndARetryActsAsTheFirst(t *testing.T) {
	t.Parallel()
	for _, point := range []string{"ingest:requests", "ingest:apply", "cancelled", "ingest:committed"} {
		t.Run(point, func(t *testing.T) {
			a, b, room := twoAdmins(t)
			c := newLNode(t, "c", a.clock)
			vote := a.change(room, Change{Kind: core.EntryAdmin, Target: c.id, Name: "sea"})
			w := a.r.rooms[room].ents[vote.Entry].Wire()
			before, rowsBefore := b.state(room), logRows(t, b, room)
			ctx := context.Background()
			if point == "cancelled" {
				cctx, cancel := context.WithCancel(ctx)
				cancel()
				ctx = cctx
			} else {
				b.m.testHook = func(p string) error {
					if p == point {
						return errors.New("injected")
					}
					return nil
				}
			}
			_, err := b.r.Receive(ctx, room, 0, w)
			b.m.testHook = nil
			if point == "ingest:committed" {

				if err != nil {
					t.Fatalf("committed batch reported as failed: %v", err)
				}

				after := b.state(room)
				b.restart()
				sameState(t, "after commit", after, b.state(room))
				if len(b.requests(room)) != 1 {
					t.Fatalf("request after commit: %+v", b.requests(room))
				}
				if res, err := b.r.Receive(context.Background(), room, 0, w); err != nil || res[0].Disposition != members.Accepted {
					t.Fatalf("retry after commit: %+v %v", res, err)
				}
				return
			}
			if err == nil {
				t.Fatal("failure not reported")
			}
			if _, err := b.r.State(room); err != nil {
				t.Fatalf("room evicted: %v", err)
			}
			sameState(t, "after failure", before, b.state(room))
			if rows := logRows(t, b, room); len(rows) != len(rowsBefore) || len(b.requests(room)) != 0 {
				t.Fatalf("written: %d rows, %d requests", len(rows), len(b.requests(room)))
			}
			res, err := b.r.Receive(context.Background(), room, 0, w)
			if err != nil || res[0].Disposition != members.Accepted || res[0].ID != vote.Entry {
				t.Fatalf("retry: %+v %v", res, err)
			}
			if qs := b.requests(room); len(qs) != 1 || qs[0].Seconds != vote.Entry {
				t.Fatalf("retry raised: %+v", qs)
			}
			after := b.state(room)
			b.restart()
			sameState(t, "retry then restart", after, b.state(room))
		})
	}
}

func TestRestartJudgesDependantsOfAnInvalidEntryAsBefore(t *testing.T) {
	t.Parallel()
	a, b, room := twoAdmins(t)
	adminB := ""
	for id, v := range a.r.rooms[room].ents {
		if v.Fields().Kind == core.EntryAdmin {
			adminB = id
		}
	}
	sign := func(f core.EntryFields) *core.Entry {
		f.Room, f.Kind, f.Target, f.Name, f.Created = room, core.EntryAdd, a.id, "x", *a.clock
		f.TargetKey = testKeys(a.id)
		e, err := core.NewEntry(b.key, f)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	x := sign(core.EntryFields{Seq: 2, Prev: adminB, Parents: []string{adminB}})
	y := sign(core.EntryFields{Seq: 3, Prev: x.ID(), Parents: []string{x.ID()}})
	obs := newLNode(t, "obs", a.clock)
	obs.pin(room, a)
	obs.pull(room, a)
	res, err := obs.r.Receive(context.Background(), room, 0, x.Wire())
	if err != nil || res[0].Disposition != members.Invalid || res[0].Reason != members.ReasonBadChain {
		t.Fatalf("x: %+v %v", res, err)
	}
	obs.restart()
	res, err = obs.r.Receive(context.Background(), room, 0, y.Wire())
	if err != nil || res[0].Disposition != members.Invalid || res[0].Reason != members.ReasonInvalidParent {
		t.Fatalf("child after restart: %+v %v", res, err)
	}
	obs.restart()
	if got := obs.r.rooms[room].state[y.ID()]; got.State != store.LogInvalid {
		t.Fatalf("stored: %+v", got)
	}
	if ws, _ := obs.r.Offer(room); len(ws) != 2 {
		t.Fatalf("invalid entries passed on: %d", len(ws))
	}
}

func TestUndecidedHistoryKeepsTheReaderWaitingUntilTheHeadArrives(t *testing.T) {
	t.Parallel()
	a, b, room := twoAdmins(t)
	a.register("alice")
	u1 := a.send(room, "alice", "u1")
	for _, r := range a.records(room) {
		b.take(r)
	}

	a2 := newLNodeAs(t, "a2", "a", a.clock)
	a2.pin(room, a)
	a2.register("alice")
	x1 := a2.send(room, "alice", "x1")
	e := newLNode(t, "e", a.clock)
	b.change(room, Change{Kind: core.EntryAdd, Target: e.id, Name: "eee"})
	e.pin(room, b)
	e.pull(room, b)
	e.register("erin")
	if p := e.state(room).Permissions[e.id]; !reflect.DeepEqual(p.From, map[string][]string{a.id: {u1}}) {
		t.Fatalf("frontier: %+v", p)
	}
	var rx1, ru1 *core.VerifiedRecord
	for _, r := range a2.records(room) {
		rx1 = r
	}
	for _, r := range a.records(room) {
		if r.ID() == u1 {
			ru1 = r
		}
	}
	if out := e.take(rx1); out != store.OutcomeStored {
		t.Fatalf("x1: %s", out)
	}
	if h, _ := e.held(room, x1); h.Reason != store.ReasonMissing || h.Record.Body() != nil {
		t.Fatalf("undecided text: %+v", h)
	}
	v, err := e.m.Inbox(context.Background(), room, "erin")

	if err != nil || len(v.Entries) != 0 || len(v.Waiting) != 0 {
		t.Fatalf("erin before the head: %+v %v", v, err)
	}
	if _, err := e.m.Seen(context.Background(), room, "erin", nil); err != nil {
		t.Fatal(err)
	}
	if cs := cursors(t, e, "erin", room); len(cs) != 0 {
		t.Fatalf("cursor moved past undecided text: %+v", cs)
	}
	e.take(ru1)
	if h, _ := e.held(room, u1); h.Reason != store.ReasonNotAdmitted {
		t.Fatalf("head: %+v", h)
	}
	if out := e.take(rx1); out != store.OutcomeRepaired {
		t.Fatalf("repair: %s", out)
	}
	if es := e.inbox(room, "erin"); len(es) != 1 || es[0].ID != x1 || es[0].Text != "x1" {
		t.Fatalf("erin after the head: %+v", es)
	}
	if cs := cursors(t, e, "erin", room); len(cs) != 1 || cs[0].Pos != 1 || cs[0].Epoch != ru1.Fields().Epoch {
		t.Fatalf("seeded cursor: %+v", cs)
	}
}
