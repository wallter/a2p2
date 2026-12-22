package mcpshim

import (
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
)

func TestTheToolsSayOnlyYouAndNewMailOnlyWhenTheyApply(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	bob, carol := newWriter(t, c, "bob"), newWriter(t, c, "carol")
	a := connectAll(t, c, "alice")
	me := agentID(t, a)
	bob.send(localapi.SendReq{Text: "to the room"})
	if s := ok(t, a, "inbox", nil); strings.Contains(s, "only_you") {
		t.Fatal(s)
	}
	q := bob.send(localapi.SendReq{Text: "yours alone", To: []string{me}})
	if s := ok(t, a, "inbox", nil); strings.Count(s, `"only_you":true`) != 1 {
		t.Fatal(s)
	}
	// Shown and not yet confirmed: no news.
	if s := ok(t, a, "reply", map[string]any{"id": q, "text": "done"}); strings.Contains(s, "unread") {
		t.Fatal(s)
	}
	id := carol.send(localapi.SendReq{Text: "also this", To: []string{me, bob.id}})
	if s := ok(t, a, "send", map[string]any{"text": "hello", "to": []string{bob.id}}); !strings.Contains(s, " 1 new unread, newest from carol@") {
		t.Fatal(s)
	}
	// carol wrote; bob was only named.
	if s := ok(t, a, "reply", map[string]any{"id": id, "text": "yes", "to": []string{"all"}}); !strings.Contains(s, `"bob@`) || !strings.Contains(s, `"carol@`) || strings.Contains(s, "unread") {
		t.Fatal(s)
	}
}
