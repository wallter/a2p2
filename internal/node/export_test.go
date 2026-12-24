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
		return "", userErr("create entry: %s", CodeBadSignature)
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

func (s *Secrets) Started() <-chan struct{} { return s.up }

func (s *Secrets) Wait() { s.wg.Wait() }
