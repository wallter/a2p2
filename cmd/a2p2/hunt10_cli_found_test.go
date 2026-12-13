package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

// A word that is not one of the five settings the usage line promises
// (files ROOM [off|carry|keep|send|ask], helpshort and helphead too) is
// refused with the usage line before anything is shown or asked: the
// command does not print an empty setting description ("files bogus ()")
// and does not ask the person to confirm a change the daemon refuses.
func TestRoomFilesRefusesAModeThatIsNotASetting(t *testing.T) {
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
