package node

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/display"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

func (r *Rooms) CreateRoom(ctx context.Context, label string) (string, error) {
	var b [16]byte
	r.m.rand(b[:])
	id := "r_" + hex.EncodeToString(b[:])
	e, err := core.NewEntry(r.m.key, core.EntryFields{Room: id, Seq: 1, Kind: core.EntryCreate, Label: label,
		Created: r.m.now()})
	if err != nil {
		return "", userErr("cannot create the room: %v", err)
	}
	v, err := e.Verified(nil)
	if err != nil {
		return "", err
	}
	if err := r.pin(ctx, v); err != nil {
		return "", err
	}
	r.mu.Lock()
	if rl := r.rooms[id]; rl != nil {
		rl.pulled = true
	}
	r.mu.Unlock()
	return id, nil
}

func remoteLabelProblem(label string) string {
	if reservedLocal(label) {
		return "its label reads as " + LocalLabel + ", the name of this machine's own room"
	}
	if display.DisplayHidden(label) {
		return "its label holds a control, direction or invisible character"
	}
	return ""
}

func (r *Rooms) ShownLabel(id, label string) string {
	return shownLabel(context.Background(), r.m.st, r.m.ID, id, label)
}

func shownLabel(_ context.Context, _ *store.Store, self, id, label string) string {
	if id == localRoomID(self) || !reservedLocal(label) {
		return label
	}
	return label + "#" + roomTag(id)
}

var errServerNotMember = errors.New("the answering machine is not a member of the room here")

func (r *Rooms) receiveJoin(ctx context.Context, jn store.Join, gen int64, book *addrbook.Book, held bool, wires ...[]byte) ([]EntryResult, error) {
	save := false
	r.mu.Lock()
	defer func() {
		r.mu.Unlock()
		if save {
			book.Save(jn.Admin)
		}
	}()
	results, err := r.receiveJoinLocked(ctx, jn.Room, gen, jn.Admin, held, wires...)

	if rl := r.rooms[jn.Room]; err == nil && book != nil && rl != nil && slices.Contains(rl.st.Members, jn.Admin) {
		save = book.LearnUnsaved(jn.Admin, jn.Addrs)
	}
	return results, err
}

func (r *Rooms) receiveJoinLocked(ctx context.Context, room string, gen int64, server string, held bool, wires ...[]byte) ([]EntryResult, error) {
	if err := r.m.hookAt("join:receive"); err != nil {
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
		return r.ingest(ctx, rl, gen, wires, nil)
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

func (r *Rooms) pinJoin(ctx context.Context, createWire []byte, invite string, gen int64) (int64, error) {
	e, err := core.ParseEntry(createWire)
	if err != nil || e.Fields().Kind != core.EntryCreate {
		return 0, userErr("bad create entry")
	}
	v, err := e.Verified(nil)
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

func (r *Rooms) Gen(room string) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rl := r.rooms[room]
	if rl == nil {
		return 0, ErrNoRoom
	}
	return rl.gen, nil
}

func (r *Rooms) Leave(ctx context.Context, room string) error { return r.leaveAt(ctx, room, 0) }

func (r *Rooms) leaveAt(ctx context.Context, room string, gen int64) error {
	err := r.leave(ctx, room, gen)
	if err == nil {
		_ = r.m.hookAt("leave:trash")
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
		r.m.dropRoomSecrets(room)
		r.m.wakes.touch(room, roomSet)
		return nil
	}
	if rl == nil || gen != 0 && rl.gen != gen {
		return ErrNoRoom
	}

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
	r.m.dropRoomSecrets(room)
	r.m.wakes.touch(room, roomSet)
	return nil
}
