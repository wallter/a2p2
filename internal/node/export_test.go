package node

import (
	"context"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// Test-only entry points into Rooms: nothing in the binary calls them.

// ReceiveRecord places a verified record received from another machine
// (step 5 calls it for pages and offers) under the membership rules, in one
// transaction: refused with store.OutcomeAuthorNotAdmitted if its author
// was never admitted here; otherwise placed as store.PutRecord places it,
// with its text kept only within this machine's permission. Storing one of
// this machine's frontier heads re-decides the text held of that author
// and seeds cursors. gen, if not zero, must be the room's generation.
// Whether the peer it came from is a member now is the caller's check
// (step 5).
func (r *Rooms) ReceiveRecord(ctx context.Context, gen int64, rec *core.VerifiedRecord) (store.Outcome, error) {
	if rec == nil || rec.ID() == "" {
		return "", store.ErrUnverified
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	f := rec.Fields()
	rl, err := r.room(f.Room)
	if err != nil {
		return "", err
	}
	if gen != 0 && gen != rl.gen {
		return "", ErrStaleGeneration
	}
	plan := r.recordPlan(rl.st, rl.lookup(nil), rec, r.m.now())
	if plan == nil {
		return store.OutcomeAuthorNotAdmitted, nil
	}
	out, err := r.m.st.PutRecordPlanned(ctx, rec, gen, plan)
	if err == nil {
		r.m.wakes.touch(f.Room)
	}
	return out, err
}

// PinRoom starts holding the log of a room this machine is joining, from
// its create entry as received (the join preview, step 4b), which is
// pinned: any other create entry for the room is refused (C1). The room's
// generation moves on, so nothing prepared under an earlier membership of
// it applies. Entries then arrive through Receive. The join itself pins
// through pinJoin, after the label checks of the joiner
// (remoteLabelProblem); PinRoom does not run them, so tests can place a
// room as an older version stored it.
func (r *Rooms) PinRoom(ctx context.Context, createWire []byte) (string, error) {
	e, err := core.ParseEntry(createWire)
	if err != nil {
		return "", userErr("bad create entry: %v", err)
	}
	if e.Fields().Kind != core.EntryCreate {
		return "", userErr("not a create entry")
	}
	v, err := e.Verified(nil) // a create entry carries its own key
	if err != nil {
		return "", userErr("create entry: %s", CodeBadSignature)
	}
	if err := r.pin(ctx, v); err != nil {
		return "", err
	}
	return v.Fields().Room, nil
}

// CheckGen reports ErrStaleGeneration unless room is held and at
// generation gen. The store repeats the check inside each write.
func (r *Rooms) CheckGen(room string, gen int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	rl := r.rooms[room]
	if rl == nil || rl.gen != gen {
		return ErrStaleGeneration
	}
	return nil
}
