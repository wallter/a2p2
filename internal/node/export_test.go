package node

import (
	"context"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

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

func (r *Rooms) PinRoom(ctx context.Context, createWire []byte) (string, error) {
	e, err := core.ParseEntry(createWire)
	if err != nil {
		return "", userErr("bad create entry: %v", err)
	}
	if e.Fields().Kind != core.EntryCreate {
		return "", userErr("not a create entry")
	}
	v, err := e.Verified(nil)
	if err != nil {
		return "", userErr("create entry: %s", core.CodeBadSignature)
	}
	if err := r.pin(ctx, v); err != nil {
		return "", err
	}
	return v.Fields().Room, nil
}

func (r *Rooms) CheckGen(room string, gen int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	rl := r.rooms[room]
	if rl == nil || rl.gen != gen {
		return ErrStaleGeneration
	}
	return nil
}

func (s *Scheduler) failed(room, peer string, err error) { s.failedAt(room, peer, err, -1) }

func (w *roomWakes) inboxWoken() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.woke
}

func (s *Surface) addressees(ctx context.Context, room string, to []string) ([]core.Addressee, error) {
	return s.addresseesWith(ctx, room, to, sendRoute{room: room})
}

func (s *Surface) History(ctx context.Context, agent, room, before string, limit int) ([]Entry, error) {
	return s.history(ctx, agent, room, limit, histRead{before: before, mark: true})
}

func (s *Surface) Search(ctx context.Context, agent, room, match, before string, limit int) ([]Entry, error) {
	return s.history(ctx, agent, room, limit, histRead{before: before, match: match, all: room == "", mark: true})
}

func (m *Machine) SetLevel(ctx context.Context, room, agent, level string) error {
	_, err := m.SetLevels(ctx, []string{room}, agent, level)
	return err
}

func (m *Machine) Skipped(ctx context.Context, room, agent string) ([]Entry, error) {
	return m.skippedPage(ctx, room, agent, nil, 0, viewWindow{})
}

func (m *Machine) Replace(ctx context.Context, room, agent, ref, text string) (Sent, error) {
	return m.amend(ctx, room, agent, ref, core.KindReplace, text)
}

func (m *Machine) Withdraw(ctx context.Context, room, agent, ref string) (Sent, error) {
	return m.amend(ctx, room, agent, ref, core.KindWithdraw, "")
}

func (m *Machine) Thread(ctx context.Context, room, root string) ([]Entry, error) {
	return m.readThread(ctx, room, root, wholeThread, "", ViewOpts{})
}

func (m *Machine) Branch(ctx context.Context, room, under string) ([]Entry, error) {
	return m.readThread(ctx, room, under, belowMessage, "", ViewOpts{})
}

func (r *Rooms) Alerts(ctx context.Context) ([]Alert, error) {
	report, err := r.report(ctx)
	if err != nil {
		return nil, err
	}
	return r.alertsForRooms(ctx, report)
}

func (r *Rooms) Receive(ctx context.Context, room string, gen int64, wires ...[]byte) ([]EntryResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rl, err := r.room(room)
	if err != nil {
		return nil, err
	}
	if gen != 0 && gen != rl.gen {
		return nil, ErrStaleGeneration
	}
	return r.ingest(ctx, rl, gen, wires, nil)
}

func (r *Rooms) Offer(room string) ([][]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rl := r.rooms[room]
	if rl == nil {
		return nil, ErrNoRoom
	}
	var out [][]byte
	for _, v := range rl.mach.Offer() {
		out = append(out, v.Wire())
	}
	return out, nil
}

func (m *Machine) amend(ctx context.Context, room, agent, ref string, k core.Kind, text string) (Sent, error) {
	return m.write(ctx, room, agent, amendDecide(m.ID, ref, k, text))
}
