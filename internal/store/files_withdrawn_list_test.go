package store

import (
	"context"
	"testing"

	"github.com/wallter/a2p2/internal/core"
)

func TestAWithdrawnListDoesNotSeedAnotherRecordsList(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	ctx := context.Background()
	tf := newTestFiles(t, s, 1, "", "listed once")
	receive(t, s, tf.msg.ID(), tf.msha, tf.man, &tf.m)
	wd := mk(t, fileKey, core.RecordFields{Seq: 2, Prev: tf.msg.ID(), Kind: core.KindWithdraw, Ref: tf.msg.ID()})
	wantOutcome(t, put(t, s, wd, t0), OutcomeStored)
	if _, err := s.SweepFiles(ctx, testRoom, "", t0); err != nil {
		t.Fatal(err)
	}
	var items []core.FileRef
	_ = s.View(ctx, func(rd *Reader) (err error) {
		items, err = rd.FileItems(testRoom, tf.msg.ID())
		return err
	})
	if len(items) != 0 {
		t.Fatalf("the withdrawn list kept %v", items)
	}
	other := mk(t, fileKey, core.RecordFields{Seq: 3, Prev: wd.ID(), Files: tf.msha})
	wantOutcome(t, put(t, s, other, t0), OutcomeStored)
	var ok bool
	_ = s.View(ctx, func(rd *Reader) (err error) {
		_, ok, err = rd.FileSet(testRoom, other.ID())
		return err
	})
	if ok {
		t.Fatal("a withdrawn list seeded another record's list")
	}
}
