package node

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

// A head this machine does not hold cannot be compared with any record, so
// no record of that author is readable until it arrives (fail closed).
func TestAnUnknownHeadHidesEverythingByItsAuthor(t *testing.T) {
	t.Parallel()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m := &Machine{ID: "me", st: st, now: time.Now}
	heads := []string{"head-not-held"}
	perm := members.Permission{From: map[string][]string{"author": heads}}
	err = m.readView(context.Background(), "room", func(v *roomView) error {
		for _, f := range []core.RecordFields{{Epoch: "e1", Seq: 1}, {Epoch: "e2", Seq: 9}} {
			acc, err := textAccess(v, perm, "author", f, "record")
			if err != nil || acc != store.TextUndecided {
				t.Errorf("%+v: access %d, err %v; want undecided", f, acc, err)
			}
		}
		if acc, err := textAccess(v, perm, "other", core.RecordFields{Seq: 1}, "record"); err != nil || acc != store.TextReadable {
			t.Errorf("author without a head: access %d, err %v", acc, err)
		}
		if at, err := frontier(v, "author", heads); err != nil || len(at) != 0 {
			t.Errorf("frontier %v, err %v; want none", at, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
