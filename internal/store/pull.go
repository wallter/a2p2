// The write transaction of one exchange with a peer: opening it, and storing the
// log entries and records that the peer sent.

package store

import (
	"context"
	"database/sql"

	"github.com/wallter/a2p2/internal/core"
)

type Tx struct {
	read  *sql.Tx
	state *txState
}

func (s *Store) Exchange(ctx context.Context, room string, gen int64, fn func(*Tx) error) (int64, error) {
	var ver int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := checkGen(tx, room, gen); err != nil {
			return err
		}
		t := &Tx{read: tx, state: stateOf(tx)}
		t.state.inboxUnchanged = true
		changesOnly(tx, room)
		if err := fn(t); err != nil {
			return err
		}
		ver = s.changes.Load() + 1
		return nil
	})
	return ver, err
}

func (t *Tx) write() *sql.Tx {
	t.state.inboxUnchanged = false
	return t.read
}

func (t *Tx) writeStreams(room string) *sql.Tx {
	tx := t.write()
	streamsChanged(tx, room)
	return tx
}

func (t *Tx) Reader() *Reader { return &Reader{tx: t.read} }

func (t *Tx) ApplyLog(b LogBatch) (int64, error) {
	t.state.view = nil // members and names count in every room
	return applyLog(t.write(), b)
}

func (t *Tx) PutRecordPlanned(r *core.VerifiedRecord, gen int64, plan func(*Reader) (RecordPlan, error)) (Outcome, error) {
	if r == nil || r.ID() == "" {
		return "", ErrUnverified
	}
	return putPlanned(t.write(), r, gen, plan)
}
