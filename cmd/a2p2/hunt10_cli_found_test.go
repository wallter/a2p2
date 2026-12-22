package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

func TestRoomFilesRefusesAModeThatIsNotASetting(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	out, serr, err := d.run(t, true, "yes\n", "room", "files", "team", "bogus")
	if err == nil || !errors.Is(err, errUsage) {
		t.Fatalf("a2p2 room files team bogus: err %v, want a usage error with the usage line", err)
	}
	if strings.Contains(serr, "Type yes") || strings.Contains(out+serr, "files bogus ()") {
		t.Fatalf("the person was asked about a change that cannot happen: out %q, stderr %q", out, serr)
	}
	if got := d.mode(t); got != store.FilesCarry {
		t.Fatalf("the setting changed to %q", got)
	}
}
