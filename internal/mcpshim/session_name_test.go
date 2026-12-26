package mcpshim

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
)

// harnessProcess stands in for a harness that runs: the daemon looks.
func harnessProcess(pid int) string { return "claude:" + strconv.Itoa(pid) }

func TestASessionWithANameOfItsOwnIsToldItByTheServer(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	open := func(id, process string) (instructions, whoami string) {
		cs := connectUnpinned(t, c, "claude", "/work/proj", localapi.Session{ID: "claude:" + id, Process: process, Shared: true})
		return cs.InitializeResult().Instructions, ok(t, cs, "whoami", nil)
	}
	first, who := open("0b0c-1111", harnessProcess(os.Getpid()))
	if first != Instructions || !strings.Contains(who, `"claude-proj@`) {
		t.Fatalf("the first: %q %s", first, who)
	}
	second, who := open("22aa-9ab3", harnessProcess(os.Getppid())) // at once: both start together
	if !strings.Contains(who, `"claude-proj-9ab3@`) {
		t.Fatalf("whoami: %s", who)
	}
	if !strings.HasPrefix(second, Instructions) || !strings.Contains(second, "Your name is claude-proj-9ab3.") || len(second) > MaxInstructionsBytes {
		t.Fatalf("%d bytes: %q", len(second), second)
	}
}

func TestSessionsThatShareAnAutomaticNameAreTold(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	at := localapi.Session{ID: "claude:0b0c-1111", Process: harnessProcess(os.Getpid()), Shared: true}
	first := connectUnpinned(t, c, "claude", "/work/proj", at)
	const told = `"also_used":"another open session has the name claude-proj too`
	if who := ok(t, first, "whoami", nil); strings.Contains(who, "also_used") {
		t.Fatalf("alone: %s", who)
	}
	// One that no list and no ID told apart when it began.
	connectUnpinned(t, c, "claude", "/work/proj", localapi.Session{ID: "claude:22aa-9ab3", Process: harnessProcess(os.Getppid())})
	if who := ok(t, first, "whoami", nil); !strings.Contains(who, told) {
		t.Fatalf("the one that was there first: %s", who)
	}
	at.Process = "claude:300"
	resumed := connectUnpinned(t, c, "claude", "/work/proj", at)
	if text := resumed.InitializeResult().Instructions; !strings.Contains(text, "Another open session shares your name and inbox") || len(text) > MaxInstructionsBytes {
		t.Fatalf("%d bytes: %q", len(text), text)
	}
	if who := ok(t, resumed, "whoami", map[string]any{"name": "lead"}); strings.Contains(who, "also_used") {
		t.Fatalf("with a name of its own: %s", who)
	}
}
