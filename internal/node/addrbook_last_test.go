package node

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

func TestAPeersLastAddressIsNeverDroppedHoweverLongItFails(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "a2p2.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := LoadAddrBook(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	b.Replace(wNode, []string{"only:1"}, bookT0)
	b.Worked(wNode, "only:1")
	for i := 0; i < 8; i++ {
		b.Failed(wNode, "only:1", bookT0.Add(time.Duration(i)*8*time.Hour))
	}
	if got := b.Addrs(wNode); len(got) != 1 || got[0] != "only:1" {
		t.Fatalf("addresses after a weekend of failures: %v", got)
	}
	st.Close()
	if st, err = store.Open(path); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if b, err = LoadAddrBook(ctx, st); err != nil {
		t.Fatal(err)
	}
	b.Keep(func(n string) bool { return n == wNode })
	if got := b.Addrs(wNode); len(got) != 1 || got[0] != "only:1" {
		t.Fatalf("addresses after a restart: %v", got)
	}
}
