package node

// A room's own story: creating it, naming it for its members, pinning a
// join to it, and leaving it.

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

// CreateRoom creates a room with this machine as its only member and
// admin: a new room id (PROTOCOL section 0) and the create entry,
// signed with this machine's key, which is pinned as the room's identity.
// The create entry is the only log entry a daemon signs without a
// confirmed request.
func (r *Rooms) CreateRoom(ctx context.Context, label string) (string, error) {
	var b [16]byte
	r.m.rand(b[:])
	id := "r_" + hex.EncodeToString(b[:])
	e, err := core.NewEntry(r.m.key, core.EntryFields{Room: id, Seq: 1, Kind: core.EntryCreate, Label: label,
		Created: r.m.now()})
	if err != nil {
		return "", userErr("cannot create the room: %v", err)
	}
	v, err := e.Verified(nil) // a create entry carries its own key
	if err != nil {
		return "", err
	}
	if err := r.pin(ctx, v); err != nil {
		return "", err
	}
	r.mu.Lock()
	if rl := r.rooms[id]; rl != nil {
		rl.pulled = true // created here in this run: exempt (maySign)
	}
	r.mu.Unlock()
	return id, nil
}

// remoteLabelProblem says why label may not name a room this machine
// starts to hold from another machine's create entry, or "". A room
// from elsewhere may not read as this machine's local room (LabelKey
// equal to LocalLabel), and its label may hold no control, direction
// or invisible character that the display would escape (DisplayHidden):
// such text could make the room pass for another one wherever it is
// shown. What the display keeps (a joiner inside an emoji, say) passes. The rule applies on receipt
// only: a room stored under an older version still loads, and is shown
// through ShownLabel.
func remoteLabelProblem(label string) string {
	if reservedLocal(label) {
		return "its label reads as " + LocalLabel + ", the name of this machine's own room"
	}
	if DisplayHidden(label) {
		return "its label holds a control, direction or invisible character"
	}
	return ""
}

// ShownLabel is how room id, stored with label, is shown to a person on
// this machine (room info, request texts, quarantine). A room other than
// this machine's local room whose label reads as local (stored by an
// older version) is shown as its label, "#" and the first 8 hex of its
// id, never as local, so that its messages never read as the local
// room's. That form depends on the room alone, so it stays the same for
// the life of the room here: a request's text a person is approving does
// not change when another room arrives. It is what agents are shown
// (ShownLabels) unless another room's label reads as it; then agents get
// a longer form and request texts still name the room by its id. Other
// labels are shown as stored; the page and the CLI draw rooms whose
// labels read alike their own way (D58).
func (r *Rooms) ShownLabel(id, label string) string {
	return shownLabel(context.Background(), r.m.st, r.m.ID, id, label)
}

// shownLabel is ShownLabel on machine self. It reads no other room, and
// takes the store only to keep the callers' form.
func shownLabel(_ context.Context, _ *store.Store, self, id, label string) string {
	if id == localRoomID(self) || !reservedLocal(label) {
		return label
	}
	return label + "#" + roomTag(id)
}

// errServerNotMember: a join answer for a room held here came from a
// machine that is not a member of it here, and its entries do not make
// it one (receiveJoin).
var errServerNotMember = errors.New("the answering machine is not a member of the room here")

// receiveJoin is Receive for the entries of a join's answer from server.
// When the room was held here before the join (held), or this machine is
// a member of it here already (by this join's earlier pages, an earlier
// run of it, or another join or pull since), the entries count only as
// for a pull (T4): if server is a member of the room here before the
// batch or after it. Otherwise nothing is stored (errServerNotMember).
// The test and the write are one step under r.mu, so a membership
// gained meanwhile is seen.
func (r *Rooms) receiveJoin(ctx context.Context, jn store.Join, gen int64, book *AddrBook, held bool, wires ...[]byte) ([]EntryResult, error) {
	save := false
	r.mu.Lock()
	defer func() {
		r.mu.Unlock()
		if save {
			book.save(jn.Admin)
		}
	}()
	results, err := r.receiveJoinLocked(ctx, jn.Room, gen, jn.Admin, held, wires...)
	// Cleanup can drop the admin while approval is pending. Restore the
	// approved route before the scheduler can see the new membership.
	if rl := r.rooms[jn.Room]; err == nil && book != nil && rl != nil && slices.Contains(rl.st.Members, jn.Admin) {
		save = book.remember(jn.Admin, jn.Addrs, store.AddrPeer, time.Time{}, true, false)
	}
	return results, err
}

func (r *Rooms) receiveJoinLocked(ctx context.Context, room string, gen int64, server string, held bool, wires ...[]byte) ([]EntryResult, error) {
	if err := hookAt("join:receive"); err != nil {
		return nil, err
	}
	rl, err := r.room(room)
	if err != nil {
		return nil, err
	}
	if gen != 0 && gen != rl.gen {
		return nil, ErrStaleGeneration
	}
	if !held && !slices.Contains(rl.st.Members, r.m.ID) {
		return r.ingest(ctx, rl, gen, wires, nil) // a room this join pinned, not yet joined: as Receive
	}
	was := slices.Contains(rl.st.Members, server)
	commit := func(ctx context.Context, b *store.LogBatch, st members.State, _ func(string) *core.VerifiedEntry, _ core.Keys) (int64, error) {
		if !was && !slices.Contains(st.Members, server) {
			return 0, errServerNotMember
		}
		if b == nil {
			return 0, nil
		}
		return r.m.st.ApplyLog(ctx, *b)
	}
	return r.ingestWith(ctx, rl, gen, wires, nil, commit)
}

func (r *Rooms) pin(ctx context.Context, v *core.VerifiedEntry) error {
	_, err := r.pinWith(ctx, v, func(row store.LogRow, ms []store.RoomMember) (int64, error) {
		f := v.Fields()
		return r.m.st.CreateLogRoom(ctx, f.Room, f.Label, row, ms, r.m.now())
	})
	return err
}

// pinJoin pins the room of the join recorded under invite from its create
// entry, in one write that checks the join is still accepted and the
// room's generation is still gen (store.JoinLogRoom), and returns the new
// generation from that write. ErrStaleGeneration: the room was held, left
// or joined since, or the join ended.
func (r *Rooms) pinJoin(ctx context.Context, createWire []byte, invite string, gen int64) (int64, error) {
	e, err := core.ParseEntry(createWire)
	if err != nil || e.Fields().Kind != core.EntryCreate {
		return 0, userErr("bad create entry")
	}
	v, err := e.Verified(nil) // a create entry carries its own key
	if err != nil {
		return 0, userErr("create entry: %s", CodeBadSignature)
	}
	return r.pinWith(ctx, v, func(row store.LogRow, ms []store.RoomMember) (int64, error) {
		return r.m.st.JoinLogRoom(ctx, invite, gen, v.Fields().Label, row, ms, r.m.now())
	})
}

func (r *Rooms) pinWith(ctx context.Context, v *core.VerifiedEntry, create func(store.LogRow, []store.RoomMember) (int64, error)) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f := v.Fields()
	if r.rooms[f.Room] != nil {
		return 0, codedErr(ErrorAlreadyDone, "room is held here already")
	}
	if r.isQuarantined(f.Room) {
		return 0, codedErr(ErrorAlreadyDone, "room is held here already, "+QuarantineText)
	}
	row := entryRow(v)
	row.State = store.LogAccepted
	rl := &roomLog{id: f.Room, label: f.Label, createID: v.ID(),
		ents: map[string]*core.VerifiedEntry{v.ID(): v}, state: map[string]store.LogRow{}}
	bare := row
	bare.Header, bare.Sig = nil, nil
	rl.state[v.ID()] = bare
	if err := r.replay(rl); err != nil {
		return 0, err
	}
	gen, err := create(row, cacheRows(rl.cache))
	if err != nil {
		return 0, err
	}
	if bare.Arrival, err = r.m.st.LogArrival(ctx, f.Room, v.ID()); err != nil {
		return 0, err
	}
	rl.state[v.ID()] = bare
	rl.gen = gen
	r.rooms[f.Room] = rl
	r.setState(f.Room, &rl.st)
	r.m.wakes.touch(f.Room, roomSet)
	return gen, nil
}

// Gen returns the room's current generation. A caller that prepares
// something to apply later (a pull request, step 5; a join, step 4b)
// records it and passes it back to Receive or ReceiveRecord, or checks it
// with CheckGen; after a leave it no longer matches.
func (r *Rooms) Gen(room string) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rl := r.rooms[room]
	if rl == nil {
		return 0, ErrNoRoom
	}
	return rl.gen, nil
}

// Leave stops carrying room (DESIGN section 7): its records, reading
// state, log and requests are deleted here, and the room stays as a local
// tombstone with a new generation, so a late response is not applied.
// Other members still list this machine until an admin removes it. A
// room set aside (Quarantined) may be left too.
//
// The room's files are deleted after mu is released, so that leaving a
// room with many files does not stall the other rooms [F68].
func (r *Rooms) Leave(ctx context.Context, room string) error { return r.leaveAt(ctx, room, 0) }

// leaveAt is Leave of the room only while it is held at generation gen (0:
// any): a room left and joined again since stays.
func (r *Rooms) leaveAt(ctx context.Context, room string, gen int64) error {
	err := r.leave(ctx, room, gen)
	if err == nil {
		_ = hookAt("leave:trash") // tests: mu is released here
		r.m.st.RunTrash(ctx)
	}
	return err
}

func (r *Rooms) leave(ctx context.Context, room string, gen int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	rl := r.rooms[room]
	if rl == nil && r.isQuarantined(room) {
		if _, err := r.m.st.LeaveRoom(ctx, room, r.m.now()); err != nil {
			return err
		}
		r.smu.Lock()
		delete(r.quarantined, room)
		r.smu.Unlock()
		r.fmu.Lock()
		delete(r.fronts, room)
		r.fmu.Unlock()
		r.m.wakes.touch(room, roomSet)
		return nil
	}
	if rl == nil || gen != 0 && rl.gen != gen {
		return ErrNoRoom
	}
	// The room is gone for State before the commit, so no decision is
	// taken against membership the store no longer has [L1]; LeaveRoom
	// then waits for the file lock with no publication open.
	end := r.beginPublish(room)
	r.setState(room, nil)
	end()
	if _, err := r.m.st.LeaveRoom(ctx, room, r.m.now()); err != nil {
		r.setState(room, &rl.st)
		return err
	}
	delete(r.rooms, room)
	r.fmu.Lock()
	delete(r.fronts, room)
	r.fmu.Unlock()
	r.m.wakes.touch(room, roomSet)
	return nil
}
