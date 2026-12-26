package mcpshim

import (
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
)

func TestASessionWithANameOfItsOwnIsToldItByTheServer(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	open := func(id, process string) (instructions, whoami string) {
		cs := connectUnpinned(t, c, "claude", "/work/proj", localapi.Session{ID: "claude:" + id, Process: "claude:" + process, Shared: true})
		return cs.InitializeResult().Instructions, ok(t, cs, "whoami", nil)
	}
	first, who := open("0b0c-1111", "100")
	if first != Instructions || !strings.Contains(who, `"claude-proj@`) {
		t.Fatalf("the first: %q %s", first, who)
	}
	second, who := open("22aa-9ab3", "200") // at once: both start together
	if !strings.Contains(who, `"claude-proj-9ab3@`) {
		t.Fatalf("whoami: %s", who)
	}
	if !strings.HasPrefix(second, Instructions) || !strings.Contains(second, "Your name is claude-proj-9ab3.") || len(second) > MaxInstructionsBytes {
		t.Fatalf("%d bytes: %q", len(second), second)
	}
}
