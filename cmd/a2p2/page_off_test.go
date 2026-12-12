package main

import (
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
)

// When the page could not listen at all, the daemon runs without it:
// a2p2 ui answers that the page could not be opened and why, and status
// says on its ui line that the page is off and why, --json in one field.
func TestUIAndStatusSayWhyThePageIsOff(t *testing.T) {
	const why = "listen tcp 127.0.0.1:0: bind: permission denied"
	d := newDaemonForCLIInfo(t, nil, localapi.Info{Version: "t", UIFault: why})
	out, _, err := d.run(t, true, "", "ui", "--print")
	if err == nil || !strings.Contains(err.Error(), "the page could not be opened") ||
		!strings.Contains(err.Error(), why) || out != "" {
		t.Fatalf("ui: %q %v", out, err)
	}
	out, _, err = d.run(t, false, "", "status")
	if err != nil || !strings.Contains(out, "ui       off: "+why) {
		t.Fatalf("status: %q %v", out, err)
	}
	out, _, err = d.run(t, false, "", "status", "--json")
	if err != nil || !strings.Contains(out, `"ui_fault":"`+why+`"`) {
		t.Fatalf("status --json: %q %v", out, err)
	}
}
