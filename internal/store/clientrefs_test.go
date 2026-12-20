package store

import (
	"context"
	"errors"
	"testing"

	"github.com/wallter/a2p2/internal/core"
)

func TestWriteRefStoresTheRecordAndItsKeyTogetherOrNeither(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	ctx := context.Background()
	m1 := mk(t, testKey("a"), core.RecordFields{})
	ref := ClientRef{Agent: "bot", Ref: "k", Digest: "d1"}
	build := func(*Reader) (*core.VerifiedRecord, error) { return m1, nil }
	if _, err := s.db.Exec(`CREATE TRIGGER fail_ref BEFORE INSERT ON client_refs BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.WriteRef(ctx, t0, ref, build); err == nil {
		t.Fatal("the key's failure was not reported")
	}
	if d := snapshot(t, s, "x"); len(d.Records) != 0 {
		t.Fatalf("the record stayed without its key: %v", d.Records)
	}
	if _, err := s.db.Exec(`DROP TRIGGER fail_ref`); err != nil {
		t.Fatal(err)
	}
	r, prior, err := s.WriteRef(ctx, t0, ref, build)
	if err != nil || prior != nil || r.ID() != m1.ID() {
		t.Fatalf("retry: %v %v %v", r, prior, err)
	}
	r, prior, err = s.WriteRef(ctx, t0, ref, func(*Reader) (*core.VerifiedRecord, error) {
		t.Fatal("a repeat ran its build")
		return nil, nil
	})
	if err != nil || r != nil || prior == nil || prior.ID != m1.ID() || prior.Room != testRoom {
		t.Fatalf("repeat: %v %+v %v", r, prior, err)
	}
	if _, _, err := s.WriteRef(ctx, t0, ClientRef{Agent: "bot", Ref: "k", Digest: "d2"}, build); !errors.Is(err, ErrClientRefOther) {
		t.Fatalf("another request: %v", err)
	}
	if d := snapshot(t, s, "x"); len(d.Records) != 1 {
		t.Fatalf("records %v", d.Records)
	}
}
