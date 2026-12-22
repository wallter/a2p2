package localapi

import (
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

func TestAnInboxCallNoLongerSetsALevel(t *testing.T) {
	t.Parallel()
	a, _ := newPair(t)
	bob := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "bob", Cwd: "/w/b"}).ID
	for _, route := range []string{"inbox", "inbox_wait", "inbox_mark"} {
		err := a.c.Call(t.Context(), route, InboxReq{Agent: bob, Level: "none", WaitMark: route == "inbox_mark"}, &InboxResp{})
		if err == nil || !strings.Contains(err.Error(), "use the level call") {
			t.Fatalf("%s: %v", route, err)
		}
	}
	if ls := call[LevelResp](t, a.c, "level", LevelReq{Agent: bob}); ls.Levels[0].Level != "addressed" {
		t.Fatalf("levels %+v", ls)
	}
}
