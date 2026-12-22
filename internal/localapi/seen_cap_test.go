package localapi

import (
	"testing"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func TestSeenRefusesMoreEntriesThanAnInboxPageBeforeDoingAnyWork(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	bob := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "bob", Cwd: "/w/b"}).ID
	entries := make([]SeenEntry, node.MaxInboxLimit+1)
	for i := range entries {
		entries[i] = SeenEntry{Key: "k", Version: "1"}
	}
	userError(t, a.c, "seen", SeenReq{Agent: bob, Entries: entries})
	call[SeenResp](t, a.c, "seen", SeenReq{Agent: bob, Entries: entries[:node.MaxInboxLimit]})
}
